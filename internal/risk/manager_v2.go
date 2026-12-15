package risk

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// TradeOutcome represents a closed trade for RiskManagerV2 state updates.
type TradeOutcome struct {
	PnL float64
}

// StrategyEdge holds historical win rate and payoff ratio for Kelly sizing.
type StrategyEdge struct {
	WinRate     float64 // 0..1
	PayoffRatio float64 // avg_win / avg_loss
}

// RiskManagerV2 enforces hard kill switches, quarter-Kelly sizing, and drawdown scaling.
type RiskManagerV2 struct {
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
}

// NewManagerV2 constructs a RiskManagerV2 initialized with configured limits.
func NewManagerV2(store *storage.Store, bus *eventbus.EventBus, limits config.RiskLimits, log zerolog.Logger) *RiskManagerV2 {
	if limits.MaxCapital <= 0 {
		limits.MaxCapital = 15000
	}
	if limits.MaxPerPosition <= 0 {
		limits.MaxPerPosition = 6500
	}
	if limits.DailyLossLimit <= 0 {
		limits.DailyLossLimit = 2000
	}
	return &RiskManagerV2{
		store:       store,
		bus:         bus,
		limits:      limits,
		log:         log,
		startingCap: limits.MaxCapital,
		currentCap:  limits.MaxCapital,
		peakCap:     limits.MaxCapital,
		edges:       make(map[string]StrategyEdge),
	}
}

// SetStrategyEdge registers win_rate (0..1) and payoff_ratio for Kelly sizing.
func (rm *RiskManagerV2) SetStrategyEdge(strategyName string, winRate, payoffRatio float64) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	rm.edges[strategyName] = StrategyEdge{WinRate: winRate, PayoffRatio: payoffRatio}
}

// CheckKillSwitch returns (active, reason, nil).
func (rm *RiskManagerV2) CheckKillSwitch(ctx context.Context) (bool, string, error) {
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
func (rm *RiskManagerV2) KellyPositionValue(strategyName string) float64 {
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
func (rm *RiskManagerV2) CalculatePositionSize(ctx context.Context, strategyName string, entryPrice, stopLoss float64) (int, error) {
	if active, reason, _ := rm.CheckKillSwitch(ctx); active {
		return 0, fmt.Errorf("kill switch active: %s", reason)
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
func (rm *RiskManagerV2) UpdateDailyState(ctx context.Context, res TradeOutcome) error {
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
		_ = bus.Publish(ctx, eventbus.NewKillSwitchEvent(trigReason))
	}
	if store != nil {
		return store.UpsertRiskState(ctx, time.Now().UTC(), st)
	}
	return nil
}

// ResetKillSwitch manually clears the kill switch.
func (rm *RiskManagerV2) ResetKillSwitch(ctx context.Context, reason string) error {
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

func (rm *RiskManagerV2) drawdownPctLocked() float64 {
	if rm.peakCap <= 0 || rm.currentCap >= rm.peakCap {
		return 0
	}
	return math.Round(((rm.peakCap-rm.currentCap)/rm.peakCap)*10000) / 100
}
