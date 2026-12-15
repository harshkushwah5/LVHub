package paper

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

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
	InsertPatternObservation(ctx context.Context, patternType string, conditions map[string]interface{}, outcome string, pnl float64) error
}

// Trader manages the internal paper trading loop: opening positions from signals,
// evaluating exits on ticks via SmartExit, and feeding outcomes to learning + risk state.
type Trader struct {
	store     PaperStore
	bus       *eventbus.EventBus
	smartExit ExitEvaluator
	riskMgr   *risk.RiskManagerV2
	log       zerolog.Logger

	targetRiskMultiple     float64
	maxConcurrentPositions int

	mu      sync.RWMutex
	openPos map[int]*storage.PaperPosition
}

// New constructs a paper Trader.
func New(store PaperStore, bus *eventbus.EventBus, smartExit ExitEvaluator, riskMgr *risk.RiskManagerV2, log zerolog.Logger) *Trader {
	return &Trader{
		store:                  store,
		bus:                    bus,
		smartExit:              smartExit,
		riskMgr:                riskMgr,
		log:                    log,
		targetRiskMultiple:     2.0,
		maxConcurrentPositions: 3,
		openPos:                make(map[int]*storage.PaperPosition),
	}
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
	}
}

// OpenPosition takes an approved options signal and opens a paper position.
func (t *Trader) OpenPosition(ctx context.Context, sig storage.OptionsSignal) (int, error) {
	if strings.EqualFold(sig.Direction, "WAIT") || sig.Direction == "" {
		return 0, fmt.Errorf("WAIT signals are not opened")
	}

	t.mu.RLock()
	openCount := len(t.openPos)
	maxConc := t.maxConcurrentPositions
	riskMult := t.targetRiskMultiple
	t.mu.RUnlock()

	if maxConc > 0 && openCount >= maxConc {
		return 0, fmt.Errorf("max concurrent paper positions (%d) reached", maxConc)
	}

	var qty int
	if t.riskMgr != nil {
		var err error
		qty, err = t.riskMgr.CalculatePositionSize(ctx, "options", sig.Premium, sig.StopLoss)
		if err != nil {
			return 0, fmt.Errorf("risk sizing rejected: %w", err)
		}
		if qty < 1 {
			return 0, fmt.Errorf("risk sizing returned zero quantity")
		}
	} else {
		qty = 1
	}

	lotSize := sig.LotSize
	if lotSize <= 0 {
		lotSize = 75
	}
	riskPerUnit := sig.Premium - sig.StopLoss
	if riskPerUnit <= 0 {
		riskPerUnit = sig.Premium * 0.3
	}
	target := sig.Premium + riskMult*riskPerUnit

	meta := map[string]interface{}{
		"confidence": sig.Confidence,
		"reason":     sig.Reason,
	}
	for k, v := range sig.Context {
		meta[k] = v
	}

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
		Float64("strike", sig.Strike).Float64("premium", sig.Premium).Int("lots", qty).
		Msg("paper position opened")

	if t.bus != nil {
		_ = t.bus.Publish(ctx, eventbus.NewTradeOpenedEvent(sig.Symbol, sig.Direction, qty, sig.Premium))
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
		_ = t.store.RecordPaperTick(ctx, storage.PaperPositionTick{
			PositionID:     pos.ID,
			Premium:        premium,
			UnderlyingSpot: underlyingSpot,
			IV:             iv,
			PnL:            unrealizedPnL,
			TickAt:         now,
		})
		_ = t.store.UpdatePaperPositionTick(ctx, pos.ID, premium, unrealizedPnL, now)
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
			_ = t.store.UpdatePaperPositionSL(ctx, pos.ID, decision.NewStopLoss)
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
		_ = t.bus.Publish(ctx, eventbus.NewTradeClosedEvent(pos.Symbol, realizedPnL))
	}

	t.recordPatternOutcome(ctx, pos, realizedPnL)

	if t.riskMgr != nil {
		_ = t.riskMgr.UpdateDailyState(ctx, risk.TradeOutcome{PnL: realizedPnL})
	}
}

func (t *Trader) recordPatternOutcome(ctx context.Context, pos *storage.PaperPosition, pnl float64) {
	if t.store == nil {
		return
	}
	conditions := map[string]interface{}{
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
	_ = t.store.InsertPatternObservation(ctx, "options_paper_trade", conditions, outcome, pnl)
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
