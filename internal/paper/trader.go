package paper

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/exit"
	"github.com/harshkushwah5/LVHub/internal/risk"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// ExitEvaluator abstracts exit.SmartExit for testing.
type ExitEvaluator interface {
	Evaluate(ctx context.Context, pos exit.OpenPosition) exit.ExitDecision
}

// PaperStore abstracts the storage methods needed by Trader.
type PaperStore interface {
	OpenPaperPosition(ctx context.Context, pos storage.PaperPosition) (int, error)
	GetOpenPaperPositions(ctx context.Context) ([]storage.PaperPosition, error)
	UpdatePaperPositionTick(ctx context.Context, id int, currentPremium, unrealizedPnL float64, lastTickAt time.Time) error
	UpdatePaperPositionSL(ctx context.Context, id int, newSL float64) error
	ClosePaperPosition(ctx context.Context, id int, exitPremium, realizedPnL float64, status, reason string, closedAt time.Time) error
	RecordPaperTick(ctx context.Context, tick storage.PaperPositionTick) error
	InsertPatternObservation(ctx context.Context, patternType string, conditions map[string]any, outcome string, pnl float64) error
}

// KillSwitchChecker is the part of risk.Manager a paper entry consults.
type KillSwitchChecker interface {
	CheckKillSwitch(ctx context.Context) (bool, string, error)
}

// Limits are the gate's own limits, applied again to every paper entry.
type Limits struct {
	MaxPerPosition  float64 // risk.max_per_position: premium x lot may not exceed it
	MaxRiskPerTrade float64 // risk.max_risk_per_trade: (premium - stop) x lot may not exceed it
	MaxConsensus    int     // risk.max_positions: open positions from the consensus track
	MaxComposer     int     // paper_trading.max_concurrent_positions: open positions from generated strategies
}

// Paper position sources, stored in the position metadata as "source".
const (
	SourceConsensus      = "consensus"
	sourceComposerPrefix = "composer:"
)

// Trader manages the internal paper trading loop: opening positions from signals,
// evaluating exits on ticks via SmartExit, and feeding outcomes to learning + risk state.
type Trader struct {
	store     PaperStore
	bus       *eventbus.EventBus
	smartExit ExitEvaluator
	riskMgr   *risk.Manager
	log       zerolog.Logger

	targetRiskMultiple     float64
	maxConcurrentPositions int
	limits                 Limits
	killSwitch             KillSwitchChecker

	mu      sync.RWMutex
	openPos map[int]*storage.PaperPosition
}

// New constructs a paper Trader.
func New(store PaperStore, bus *eventbus.EventBus, smartExit ExitEvaluator, riskMgr *risk.Manager, log zerolog.Logger) *Trader {
	t := &Trader{
		store:                  store,
		bus:                    bus,
		smartExit:              smartExit,
		riskMgr:                riskMgr,
		log:                    log,
		targetRiskMultiple:     2.0,
		maxConcurrentPositions: 3,
		openPos:                make(map[int]*storage.PaperPosition),
	}
	if riskMgr != nil {
		t.killSwitch = riskMgr
		l := riskMgr.Limits()
		t.limits = Limits{MaxPerPosition: l.MaxPerPosition, MaxRiskPerTrade: l.MaxRiskPerTrade, MaxConsensus: l.MaxPositions, MaxComposer: 3}
	}
	return t
}

// SetLimits sets the limits every paper entry is checked against (the gate's limits).
func (t *Trader) SetLimits(l Limits) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.limits = l
	if l.MaxComposer > 0 {
		t.maxConcurrentPositions = l.MaxComposer
	}
}

// SetKillSwitch replaces the kill-switch check (tests).
func (t *Trader) SetKillSwitch(k KillSwitchChecker) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.killSwitch = k
}

// Configure sets target risk multiple and max concurrent positions.
func (t *Trader) Configure(targetRiskMultiple float64, maxConcurrent int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if targetRiskMultiple > 0 {
		t.targetRiskMultiple = targetRiskMultiple
	}
	if maxConcurrent > 0 {
		t.maxConcurrentPositions = maxConcurrent
		t.limits.MaxComposer = maxConcurrent
	}
}

// SourceOf names the track a signal belongs to: "composer:<strategy name>" for a generated
// strategy (its Reason carries that prefix), else "consensus".
func SourceOf(sig storage.OptionsSignal) string {
	if strings.HasPrefix(sig.Reason, sourceComposerPrefix) {
		return sig.Reason
	}
	return SourceConsensus
}

// positionSource reads a position's source; positions opened before sources were recorded
// count as composer when they carry a strategy_id, else as consensus.
func positionSource(p *storage.PaperPosition) string {
	if p.Metadata != nil {
		if s, ok := p.Metadata["source"].(string); ok && s != "" {
			return s
		}
		if _, ok := p.Metadata["strategy_id"]; ok {
			return sourceComposerPrefix + "unknown"
		}
	}
	return SourceConsensus
}

func isComposer(source string) bool { return strings.HasPrefix(source, sourceComposerPrefix) }

// OpenCount returns the open positions of one track: consensus, or all composer strategies.
func (t *Trader) OpenCount(composer bool) int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	n := 0
	for _, p := range t.openPos {
		if isComposer(positionSource(p)) == composer {
			n++
		}
	}
	return n
}

// CheckEntry applies the paper entry rules to one lot of lotSize units and returns the reason
// for a rejection, or "" when the entry is allowed. The checks mirror the release gate:
// kill switch, a real premium, a stop below the premium, the per-trade risk limit and the
// per-position limit, in that order.
func CheckEntry(l Limits, killActive bool, killReason string, premium, stop float64, lotSize int) string {
	lot := float64(lotSize)
	switch {
	case killActive:
		return "kill switch active: " + killReason
	case lotSize <= 0:
		return "lot size unknown"
	case premium <= 0:
		return fmt.Sprintf("premium %.2f <= 0", premium)
	case stop <= 0 || stop >= premium:
		return fmt.Sprintf("stop %.2f must be above 0 and below premium %.2f", stop, premium)
	case l.MaxRiskPerTrade <= 0 || l.MaxPerPosition <= 0:
		return "risk limits not configured"
	case (premium-stop)*lot > l.MaxRiskPerTrade:
		return fmt.Sprintf("max_risk_per_trade: (%.2f - %.2f) x %d = %.2f > %.2f", premium, stop, lotSize, (premium-stop)*lot, l.MaxRiskPerTrade)
	case premium*lot > l.MaxPerPosition:
		return fmt.Sprintf("max_per_position: %.2f x %d = %.2f > %.2f", premium, lotSize, premium*lot, l.MaxPerPosition)
	}
	return ""
}

// OpenPosition opens a paper position for an approved options signal, on the track SourceOf(sig) names.
func (t *Trader) OpenPosition(ctx context.Context, sig storage.OptionsSignal) (int, error) {
	return t.Open(ctx, sig, SourceOf(sig))
}

// Open opens exactly one lot (units = the signal's lot size) for source, after the same limits the
// release gate applies. Kelly sizing is not used: it needs a measured win rate and payoff, and the
// defaults are assumptions. Every rejection is logged with its reason.
func (t *Trader) Open(ctx context.Context, sig storage.OptionsSignal, source string) (int, error) {
	reject := func(reason string) (int, error) {
		t.log.Warn().Str("symbol", sig.Symbol).Str("source", source).Str("reason", reason).Msg("paper entry rejected")
		return 0, fmt.Errorf("paper entry rejected: %s", reason)
	}
	if strings.EqualFold(sig.Direction, "WAIT") || sig.Direction == "" {
		return reject("WAIT signals are not opened")
	}
	if source == "" {
		source = SourceConsensus
	}

	t.mu.RLock()
	limits := t.limits
	riskMult := t.targetRiskMultiple
	ks := t.killSwitch
	t.mu.RUnlock()

	composerTrack := isComposer(source)
	open := t.OpenCount(composerTrack)
	if composerTrack && limits.MaxComposer > 0 && open >= limits.MaxComposer {
		return reject(fmt.Sprintf("composer strategies already hold %d open paper positions (paper_trading.max_concurrent_positions %d)", open, limits.MaxComposer))
	}
	if !composerTrack && limits.MaxConsensus > 0 && open >= limits.MaxConsensus {
		return reject(fmt.Sprintf("consensus already holds %d open paper positions (risk.max_positions %d)", open, limits.MaxConsensus))
	}

	killActive, killReason := false, ""
	if ks != nil {
		var killActiveErr error
		killActive, killReason, killActiveErr = ks.CheckKillSwitch(ctx)
		if killActiveErr != nil {
			t.log.Warn().Err(killActiveErr).Msg("check kill switch failed")
		}
	}
	lotSize := sig.LotSize
	if lotSize <= 0 {
		lotSize = clients.ResolveLotSize(ctx, sig.Symbol, "paper entry")
	}
	if reason := CheckEntry(limits, killActive, killReason, sig.Premium, sig.StopLoss, lotSize); reason != "" {
		return reject(reason)
	}
	const qty = 1 // lots
	target := sig.Premium + riskMult*(sig.Premium-sig.StopLoss)

	meta := map[string]any{
		"confidence": sig.Confidence,
		"reason":     sig.Reason,
	}
	for k, v := range sig.Context {
		meta[k] = v
	}
	meta["source"] = source

	pos := storage.PaperPosition{
		SignalID:       sig.ID,
		Symbol:         sig.Symbol,
		OptionType:     sig.Direction,
		Strike:         sig.Strike,
		Expiry:         sig.Expiry,
		EntryPremium:   sig.Premium,
		LotSize:        lotSize,
		Lots:           qty,
		StopLoss:       sig.StopLoss,
		Target:         target,
		CurrentPremium: sig.Premium,
		Status:         "open",
		OpenedAt:       time.Now().UTC(),
		Metadata:       meta,
	}

	id := 1
	if t.store != nil {
		var err error
		id, err = t.store.OpenPaperPosition(ctx, pos)
		if err != nil {
			return 0, err
		}
	}
	pos.ID = id

	t.mu.Lock()
	t.openPos[id] = &pos
	t.mu.Unlock()

	t.log.Info().Int("position_id", id).Str("symbol", sig.Symbol).Str("type", sig.Direction).
		Float64("strike", sig.Strike).Float64("premium", sig.Premium).Int("lots", qty).Int("units", qty*lotSize).
		Str("source", source).Msg("paper position opened")

	if t.bus != nil {
		if err := t.bus.Publish(ctx, eventbus.NewTradeOpenedEvent(sig.Symbol, sig.Direction, qty, sig.Premium)); err != nil {
			t.log.Warn().Err(err).Msg("publish trade opened event failed")
		}
	}

	return id, nil
}

// LoadOpenPositions loads any open positions from DB on startup (recover from restart).
func (t *Trader) LoadOpenPositions(ctx context.Context) error {
	if t.store == nil {
		return nil
	}
	positions, err := t.store.GetOpenPaperPositions(ctx)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range positions {
		p := positions[i]
		t.openPos[p.ID] = &p
	}
	t.log.Info().Int("count", len(positions)).Msg("loaded open paper positions from DB")
	return nil
}

// GetOpenPositions returns a snapshot of currently open in-memory paper positions.
func (t *Trader) GetOpenPositions() []storage.PaperPosition {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]storage.PaperPosition, 0, len(t.openPos))
	for _, p := range t.openPos {
		out = append(out, *p)
	}
	return out
}

// ManualClose closes an open paper position at exitPremium (or current premium if <= 0).
func (t *Trader) ManualClose(ctx context.Context, id int, exitPremium float64) error {
	t.mu.RLock()
	pos, ok := t.openPos[id]
	t.mu.RUnlock()
	if !ok {
		return fmt.Errorf("paper position %d not found or already closed", id)
	}
	if exitPremium <= 0 {
		exitPremium = pos.CurrentPremium
	}
	t.closePosition(ctx, pos, exitPremium, "manual close", "closed_manual")
	return nil
}

// OnTick updates each open position's premium from a new price tick and evaluates exit.
func (t *Trader) OnTick(ctx context.Context, symbol string, premium, underlyingSpot, iv float64) {
	t.mu.RLock()
	positions := make([]*storage.PaperPosition, 0, len(t.openPos))
	for _, p := range t.openPos {
		if strings.EqualFold(p.Symbol, symbol) && p.Status == "open" {
			positions = append(positions, p)
		}
	}
	t.mu.RUnlock()

	for _, pos := range positions {
		t.updateAndEvaluate(ctx, pos, premium, underlyingSpot, iv)
	}
}

func (t *Trader) updateAndEvaluate(ctx context.Context, pos *storage.PaperPosition, premium, underlyingSpot, iv float64) {
	// For option buying (both CE and PE), option premium gain is (premium - entryPremium).
	pnlPerUnit := premium - pos.EntryPremium
	unrealizedPnL := pnlPerUnit * float64(pos.LotSize*pos.Lots)

	now := time.Now().UTC()
	pos.CurrentPremium = premium
	pos.UnrealizedPnL = unrealizedPnL
	pos.LastTickAt = &now

	if t.store != nil {
		if err := t.store.RecordPaperTick(ctx, storage.PaperPositionTick{
			PositionID:     pos.ID,
			Premium:        premium,
			UnderlyingSpot: underlyingSpot,
			IV:             iv,
			PnL:            unrealizedPnL,
			TickAt:         now,
		}); err != nil {
			t.log.Warn().Err(err).Msg("record paper tick failed")
		}
		if err := t.store.UpdatePaperPositionTick(ctx, pos.ID, premium, unrealizedPnL, now); err != nil {
			t.log.Warn().Err(err).Msg("update paper position tick failed")
		}
	}

	var entryIV float64
	if pos.Metadata != nil {
		switch v := pos.Metadata["entry_iv"].(type) {
		case float64:
			entryIV = v
		case int:
			entryIV = float64(v)
		}
	}

	var tte time.Duration
	if !pos.Expiry.IsZero() {
		tte = time.Until(pos.Expiry)
	}

	var decision exit.ExitDecision
	if t.smartExit != nil {
		decision = t.smartExit.Evaluate(ctx, exit.OpenPosition{
			Symbol:       pos.Symbol,
			Qty:          pos.Lots,
			EntryPrice:   pos.EntryPremium,
			CurrentPrice: premium,
			StopLoss:     pos.StopLoss,
			TargetPrice:  pos.Target,
			IsOption:     true,
			EntryIV:      entryIV,
			CurrentIV:    iv,
			TimeToExpiry: tte,
		})
	} else {
		decision = exit.ExitDecision{Action: "hold"}
	}

	// Enforce hard stop loss and hard target when SmartExit holds
	if decision.Action == "hold" {
		if pos.StopLoss > 0 && premium <= pos.StopLoss {
			decision = exit.ExitDecision{Action: "exit_full", Reason: "stop_loss hit"}
		} else if pos.Target > 0 && premium >= pos.Target {
			decision = exit.ExitDecision{Action: "exit_full", Reason: "target hit"}
		}
	}

	switch decision.Action {
	case "exit_full":
		t.closePosition(ctx, pos, premium, decision.Reason, classifyCloseStatus(decision.Reason))
	case "exit_partial":
		t.closePosition(ctx, pos, premium, "partial_as_full:"+decision.Reason, "closed_target")
	case "tighten_sl":
		pos.StopLoss = decision.NewStopLoss
		if t.store != nil {
			if err := t.store.UpdatePaperPositionSL(ctx, pos.ID, decision.NewStopLoss); err != nil {
				t.log.Warn().Err(err).Msg("update paper position sl failed")
			}
		}
		t.log.Info().Int("position_id", pos.ID).Float64("new_sl", decision.NewStopLoss).Msg("stop loss tightened")
	}
}

func (t *Trader) closePosition(ctx context.Context, pos *storage.PaperPosition, exitPremium float64, reason, status string) {
	realizedPnL := (exitPremium - pos.EntryPremium) * float64(pos.LotSize*pos.Lots)
	now := time.Now().UTC()

	if t.store != nil {
		if err := t.store.ClosePaperPosition(ctx, pos.ID, exitPremium, realizedPnL, status, reason, now); err != nil {
			t.log.Error().Err(err).Int("position_id", pos.ID).Msg("failed closing paper position")
			return
		}
	}

	pos.Status = status
	pos.ExitPremium = exitPremium
	pos.RealizedPnL = realizedPnL
	pos.CloseReason = reason
	pos.ClosedAt = &now

	t.mu.Lock()
	delete(t.openPos, pos.ID)
	t.mu.Unlock()

	t.log.Info().Int("position_id", pos.ID).Float64("pnl", realizedPnL).Str("reason", reason).
		Msg("paper position closed")

	if t.bus != nil {
		if err := t.bus.Publish(ctx, eventbus.NewTradeClosedEvent(pos.Symbol, realizedPnL)); err != nil {
			t.log.Warn().Err(err).Msg("publish trade closed event failed")
		}
	}

	t.recordPatternOutcome(ctx, pos, realizedPnL)

	if t.riskMgr != nil {
		if err := t.riskMgr.UpdateDailyState(ctx, risk.TradeOutcome{PnL: realizedPnL}); err != nil {
			t.log.Warn().Err(err).Msg("update daily state failed")
		}
	}
}

func (t *Trader) recordPatternOutcome(ctx context.Context, pos *storage.PaperPosition, pnl float64) {
	if t.store == nil {
		return
	}
	conditions := map[string]any{
		"symbol":      pos.Symbol,
		"option_type": pos.OptionType,
		"lots":        pos.Lots,
	}
	for k, v := range pos.Metadata {
		conditions[k] = v
	}
	outcome := "loss"
	if pnl > 0 {
		outcome = "win"
	}
	if err := t.store.InsertPatternObservation(ctx, "options_paper_trade", conditions, outcome, pnl); err != nil {
		t.log.Warn().Err(err).Msg("insert pattern observation failed")
	}
}

func classifyCloseStatus(reason string) string {
	r := strings.ToLower(reason)
	switch {
	case strings.Contains(r, "target"):
		return "closed_target"
	case strings.Contains(r, "stop_loss") || strings.Contains(r, "sl"):
		return "closed_sl"
	case strings.Contains(r, "iv crush") || strings.Contains(r, "iv_crush"):
		return "closed_iv_crush"
	case strings.Contains(r, "time_decay") || strings.Contains(r, "tte"):
		return "closed_time"
	default:
		return "closed_manual"
	}
}
