package risk

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/audit"
	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// TradeOutcome represents a closed trade for Manager state updates.
type TradeOutcome struct {
	PnL float64
}

// StrategyEdge holds historical win rate and payoff ratio for Kelly sizing.
type StrategyEdge struct {
	WinRate     float64 // 0..1
	PayoffRatio float64 // avg_win / avg_loss
}

// Manager enforces hard kill switches, quarter-Kelly sizing, and drawdown scaling.
type Manager struct {
	mu     sync.Mutex
	store  *storage.Store
	bus    *eventbus.EventBus
	limits config.RiskLimits
	log    zerolog.Logger

	startingCap       float64
	currentCap        float64
	peakCap           float64
	dailyLoss         float64
	consecutiveLosses int
	tradesCount       int
	winsCount         int
	killSwitchActive  bool
	killSwitchReason  string
	edges             map[string]StrategyEdge
	audit             *audit.Logger
	orderTimestamps   []time.Time
	dailyTurnover     float64
	turnoverDay       string
	sentSignalIDs     map[int64]bool
}

// NewManager constructs a Manager initialized with configured limits.
func NewManager(store *storage.Store, bus *eventbus.EventBus, limits config.RiskLimits, log zerolog.Logger) *Manager {
	if limits.MaxCapital <= 0 {
		limits.MaxCapital = 15000
	}
	if limits.MaxPerPosition <= 0 {
		limits.MaxPerPosition = 6500
	}
	if limits.DailyLossLimit <= 0 {
		limits.DailyLossLimit = 2000
	}
	return &Manager{
		store:         store,
		bus:           bus,
		limits:        limits,
		log:           log,
		startingCap:   limits.MaxCapital,
		currentCap:    limits.MaxCapital,
		peakCap:       limits.MaxCapital,
		edges:         make(map[string]StrategyEdge),
		sentSignalIDs: make(map[int64]bool),
		turnoverDay:   time.Now().UTC().Format("2006-01-02"),
	}
}

// Limits returns the configured risk limits.
func (rm *Manager) Limits() config.RiskLimits {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	return rm.limits
}

// AttachAudit attaches an append-only audit logger to Manager.
func (rm *Manager) AttachAudit(al *audit.Logger) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	rm.audit = al
}

// SetStrategyEdge registers win_rate (0..1) and payoff_ratio for Kelly sizing.
func (rm *Manager) SetStrategyEdge(strategyName string, winRate, payoffRatio float64) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	rm.edges[strategyName] = StrategyEdge{WinRate: winRate, PayoffRatio: payoffRatio}
}

// CheckKillSwitch returns (active, reason, nil).
func (rm *Manager) CheckKillSwitch(ctx context.Context) (bool, string, error) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if rm.killSwitchActive {
		return true, rm.killSwitchReason, nil
	}
	if rm.store != nil {
		if st, err := rm.store.GetRiskState(ctx, time.Now().UTC()); err == nil && st != nil && st.KillSwitchActive {
			rm.killSwitchActive = true
			rm.killSwitchReason = st.KillSwitchReason
			return true, st.KillSwitchReason, nil
		}
	}
	return false, "", nil
}

// KellyPositionValue computes quarter-Kelly position size capped at MaxPerPosition and scaled by drawdown.
// It stays available to the API, but nothing sizes with it: a Kelly fraction needs a measured win rate
// and payoff, and without a registered edge the defaults (win rate 0.55, payoff 1.5) are assumptions.
// Paper entries are one lot checked against the gate's limits (paper.Trader.Open).
func (rm *Manager) KellyPositionValue(strategyName string) float64 {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	if rm.killSwitchActive {
		return 0
	}
	edge, ok := rm.edges[strategyName]
	if !ok {
		edge = StrategyEdge{WinRate: 0.55, PayoffRatio: 1.5}
	}
	if edge.PayoffRatio <= 0 {
		return 0
	}

	// kelly_fraction = (p * (b + 1) - 1) / b
	kelly := (edge.WinRate*(edge.PayoffRatio+1.0) - 1.0) / edge.PayoffRatio
	if kelly <= 0 {
		return 0
	}
	size := 0.25 * kelly * rm.currentCap
	if size > rm.limits.MaxPerPosition {
		size = rm.limits.MaxPerPosition
	}

	ddPct := rm.drawdownPctLocked()
	if ddPct > 15.0 {
		size *= 0.25
	} else if ddPct > 10.0 {
		size *= 0.50
	}

	if size < 1000.0 {
		return 0
	}
	return math.Round(size*100) / 100
}

// CalculatePositionSize returns trade quantity based on quarter-Kelly sizing and drawdown scaling.
// Not used for paper entries; see KellyPositionValue.
func (rm *Manager) CalculatePositionSize(ctx context.Context, strategyName string, entryPrice, stopLoss float64) (int, error) {
	killActive, killReason, killErr := rm.CheckKillSwitch(ctx)
	if killErr != nil {
		rm.log.Warn().Err(killErr).Msg("check kill switch failed")
	}
	if killActive {
		return 0, fmt.Errorf("kill switch active: %s", killReason)
	}
	if entryPrice <= 0 {
		return 0, fmt.Errorf("invalid entry price")
	}
	val := rm.KellyPositionValue(strategyName)
	if val < 1000.0 {
		return 0, nil
	}
	qty := int(math.Floor(val / entryPrice))
	if qty <= 0 {
		return 0, nil
	}
	return qty, nil
}

// UpdateDailyState updates capital, drawdown, consecutive losses, and triggers kill switches if breached.
func (rm *Manager) UpdateDailyState(ctx context.Context, res TradeOutcome) error {
	rm.mu.Lock()
	rm.tradesCount++
	rm.currentCap += res.PnL
	if rm.currentCap > rm.peakCap {
		rm.peakCap = rm.currentCap
	}
	if res.PnL >= 0 {
		rm.winsCount++
		rm.consecutiveLosses = 0
	} else {
		rm.dailyLoss += math.Abs(res.PnL)
		rm.consecutiveLosses++
	}

	ddPct := rm.drawdownPctLocked()
	var trigReason string
	switch {
	case rm.dailyLoss >= rm.limits.DailyLossLimit:
		trigReason = fmt.Sprintf("daily loss %.2f >= limit %.2f", rm.dailyLoss, rm.limits.DailyLossLimit)
	case rm.consecutiveLosses >= 5:
		trigReason = fmt.Sprintf("consecutive losses reached %d", rm.consecutiveLosses)
	case ddPct > 20.0:
		trigReason = fmt.Sprintf("capital drawdown %.2f%% > 20%%", ddPct)
	}
	if trigReason != "" {
		rm.killSwitchActive = true
		rm.killSwitchReason = trigReason
	}
	st := storage.RiskState{
		Date:             time.Now().UTC(),
		StartingCapital:  rm.startingCap,
		CurrentCapital:   rm.currentCap,
		PeakCapital:      rm.peakCap,
		DrawdownPct:      ddPct,
		TradesCount:      rm.tradesCount,
		WinsCount:        rm.winsCount,
		KillSwitchActive: rm.killSwitchActive,
		KillSwitchReason: rm.killSwitchReason,
	}
	bus := rm.bus
	store := rm.store
	rm.mu.Unlock()

	if trigReason != "" && bus != nil {
		if err := bus.Publish(ctx, eventbus.NewKillSwitchEvent(trigReason)); err != nil {
			rm.log.Warn().Err(err).Msg("publish kill switch event failed")
		}
	}
	if store != nil {
		return store.UpsertRiskState(ctx, time.Now().UTC(), st)
	}
	return nil
}

// ResetKillSwitch manually clears the kill switch.
func (rm *Manager) ResetKillSwitch(ctx context.Context, reason string) error {
	rm.mu.Lock()
	rm.killSwitchActive = false
	rm.killSwitchReason = ""
	rm.consecutiveLosses = 0
	rm.dailyLoss = 0
	st := storage.RiskState{
		Date:             time.Now().UTC(),
		StartingCapital:  rm.startingCap,
		CurrentCapital:   rm.currentCap,
		PeakCapital:      rm.peakCap,
		DrawdownPct:      rm.drawdownPctLocked(),
		TradesCount:      rm.tradesCount,
		WinsCount:        rm.winsCount,
		KillSwitchActive: false,
		KillSwitchReason: "reset: " + reason,
	}
	store := rm.store
	rm.mu.Unlock()

	if store != nil {
		return store.UpsertRiskState(ctx, time.Now().UTC(), st)
	}
	return nil
}

func (rm *Manager) drawdownPctLocked() float64 {
	if rm.peakCap <= 0 || rm.currentCap >= rm.peakCap {
		return 0
	}
	return math.Round(((rm.peakCap-rm.currentCap)/rm.peakCap)*10000) / 100
}

// ValidateOrderSafety enforces per-minute order throttle (max 3/min), daily turnover cap (5x capital),
// price sanity (<= 2% diff from LTP, <= 0.5% spread), and signal_id replay protection.
func (rm *Manager) ValidateOrderSafety(ctx context.Context, signalID int64, symbol string, signalPrice, marketLTP, bid, ask, orderValue float64) error {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	if rm.turnoverDay != day {
		rm.turnoverDay = day
		rm.dailyTurnover = 0
	}

	// 1. Signal replay protection
	if signalID > 0 && rm.sentSignalIDs[signalID] {
		if rm.audit != nil {
			rm.audit.Record(ctx, "trade_replay_blocked", "system", symbol, map[string]any{"signal_id": signalID}, "denied")
		}
		return fmt.Errorf("signal_id %d already executed (replay blocked)", signalID)
	}

	// 2. Per-minute order throttle (max 3 orders/min globally)
	cutoff := now.Add(-1 * time.Minute)
	recent := rm.orderTimestamps[:0]
	for _, ts := range rm.orderTimestamps {
		if ts.After(cutoff) {
			recent = append(recent, ts)
		}
	}
	rm.orderTimestamps = recent
	if len(rm.orderTimestamps) >= 3 {
		if rm.audit != nil {
			rm.audit.Record(ctx, "order_throttle_exceeded", "system", symbol, map[string]any{"orders_last_min": len(rm.orderTimestamps)}, "denied")
		}
		return fmt.Errorf("per-minute order throttle exceeded (max 3 orders/minute)")
	}

	// 3. Daily turnover cap (5x starting capital)
	turnoverCap := 5.0 * rm.startingCap
	absVal := math.Abs(orderValue)
	if rm.dailyTurnover+absVal > turnoverCap {
		if rm.audit != nil {
			rm.audit.Record(ctx, "daily_turnover_cap_hit", "system", symbol, map[string]any{"daily_turnover": rm.dailyTurnover, "order_value": absVal, "cap": turnoverCap}, "denied")
		}
		return fmt.Errorf("daily turnover cap exceeded: %.2f + %.2f > %.2f", rm.dailyTurnover, absVal, turnoverCap)
	}

	// 4. Price sanity check (>2% deviation from LTP or >0.5% spread)
	if marketLTP > 0 && signalPrice > 0 {
		diffPct := math.Abs(signalPrice-marketLTP) / marketLTP
		if diffPct > 0.02 {
			if rm.audit != nil {
				rm.audit.Record(ctx, "price_sanity_rejected", "system", symbol, map[string]any{"signal_price": signalPrice, "market_ltp": marketLTP, "diff_pct": diffPct}, "denied")
			}
			return fmt.Errorf("stale signal price %.2f differs from LTP %.2f by %.2f%% (>2%%)", signalPrice, marketLTP, diffPct*100)
		}
	}
	if marketLTP > 0 && ask > bid {
		spreadPct := (ask - bid) / marketLTP
		if spreadPct > 0.005 {
			if rm.audit != nil {
				rm.audit.Record(ctx, "spread_sanity_rejected", "system", symbol, map[string]any{"bid": bid, "ask": ask, "ltp": marketLTP, "spread_pct": spreadPct}, "denied")
			}
			return fmt.Errorf("illiquid spread %.2f%% (>0.5%% of LTP)", spreadPct*100)
		}
	}

	rm.orderTimestamps = append(rm.orderTimestamps, now)
	rm.dailyTurnover += absVal
	if signalID > 0 {
		rm.sentSignalIDs[signalID] = true
	}
	return nil
}
