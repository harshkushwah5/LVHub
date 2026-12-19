package paper

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/exit"
	"github.com/harshkushwah5/LVHub/internal/risk"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

type mockPaperStore struct {
	mu           sync.Mutex
	nextID       int
	positions    map[int]storage.PaperPosition
	ticks        []storage.PaperPositionTick
	observations []struct {
		patternType string
		outcome     string
		pnl         float64
	}
}

func newMockPaperStore() *mockPaperStore {
	return &mockPaperStore{
		nextID:    1,
		positions: make(map[int]storage.PaperPosition),
	}
}

func (m *mockPaperStore) OpenPaperPosition(_ context.Context, pos storage.PaperPosition) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextID
	m.nextID++
	pos.ID = id
	m.positions[id] = pos
	return id, nil
}

func (m *mockPaperStore) GetOpenPaperPositions(_ context.Context) ([]storage.PaperPosition, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []storage.PaperPosition
	for _, p := range m.positions {
		if p.Status == "open" {
			out = append(out, p)
		}
	}
	return out, nil
}

func (m *mockPaperStore) UpdatePaperPositionTick(_ context.Context, id int, currentPremium, unrealizedPnL float64, lastTickAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.positions[id]; ok {
		p.CurrentPremium = currentPremium
		p.UnrealizedPnL = unrealizedPnL
		p.LastTickAt = &lastTickAt
		m.positions[id] = p
	}
	return nil
}

func (m *mockPaperStore) UpdatePaperPositionSL(_ context.Context, id int, newSL float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.positions[id]; ok {
		p.StopLoss = newSL
		m.positions[id] = p
	}
	return nil
}

func (m *mockPaperStore) ClosePaperPosition(_ context.Context, id int, exitPremium, realizedPnL float64, status, reason string, closedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.positions[id]; ok {
		p.ExitPremium = exitPremium
		p.CurrentPremium = exitPremium
		p.RealizedPnL = realizedPnL
		p.UnrealizedPnL = 0
		p.Status = status
		p.CloseReason = reason
		p.ClosedAt = &closedAt
		m.positions[id] = p
	}
	return nil
}

func (m *mockPaperStore) RecordPaperTick(_ context.Context, tick storage.PaperPositionTick) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ticks = append(m.ticks, tick)
	return nil
}

func (m *mockPaperStore) InsertPatternObservation(_ context.Context, patternType string, _ map[string]interface{}, outcome string, pnl float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.observations = append(m.observations, struct {
		patternType string
		outcome     string
		pnl         float64
	}{patternType: patternType, outcome: outcome, pnl: pnl})
	return nil
}

type mockExitEvaluator struct {
	decision exit.ExitDecision
}

func (m *mockExitEvaluator) Evaluate(_ context.Context, _ exit.OpenPosition) exit.ExitDecision {
	return m.decision
}

// shippedLimits are config.yaml's risk limits: max_per_position 6,500, max_risk_per_trade 750.
func shippedLimits() config.RiskLimits {
	return config.RiskLimits{MaxCapital: 15000, MaxPerPosition: 6500, MaxPositions: 3, MaxRiskPerTrade: 750, DailyLossLimit: 2000}
}

type stubKill struct {
	active bool
	reason string
}

func (k stubKill) CheckKillSwitch(context.Context) (bool, string, error) {
	return k.active, k.reason, nil
}

func TestOpenPositionHappyAndRejects(t *testing.T) {
	ctx := context.Background()
	bus := eventbus.New(zerolog.Nop())
	defer bus.Close()
	openedCh := bus.Subscribe(eventbus.EventTradeOpened, 4)

	st := newMockPaperStore()
	rm := risk.NewManagerV2(nil, bus, shippedLimits(), zerolog.Nop())
	rm.SetStrategyEdge("options", 0.60, 2.0)

	tr := New(st, bus, &mockExitEvaluator{decision: exit.ExitDecision{Action: "hold"}}, rm, zerolog.Nop())

	// 1. Reject WAIT signal
	_, err := tr.OpenPosition(ctx, storage.OptionsSignal{Symbol: "NIFTY", Direction: "WAIT", Premium: 100, StopLoss: 70})
	require.Error(t, err)

	// 2. Kelly no longer sizes paper entries. This used to be rejected because a negative Kelly edge
	// gave zero quantity; the rule now is one lot against the gate's limits, so the same signal
	// (premium 100, stop 80, lot 65) is rejected on risk: (100 - 80) x 65 = 1,300 > 750.
	rmZero := risk.NewManagerV2(nil, bus, shippedLimits(), zerolog.Nop())
	rmZero.SetStrategyEdge("options", 0.20, 1.0)
	trZero := New(st, bus, &mockExitEvaluator{decision: exit.ExitDecision{Action: "hold"}}, rmZero, zerolog.Nop())
	_, err = trZero.OpenPosition(ctx, storage.OptionsSignal{Symbol: "NIFTY", Direction: "CE", Premium: 100, StopLoss: 80, LotSize: 65})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "max_risk_per_trade")

	// 3. Happy path: premium 30, stop 21, lot 65 -> one lot, 65 units.
	// Risk (30 - 21) x 65 = 585 <= 750; position 30 x 65 = 1,950 <= 6,500.
	id, err := tr.OpenPosition(ctx, storage.OptionsSignal{
		ID:         11,
		Symbol:     "NIFTY",
		Direction:  "CE",
		Strike:     24500,
		Expiry:     time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC),
		Premium:    30,
		LotSize:    65,
		StopLoss:   21,
		Confidence: 75,
		Reason:     "long_buildup",
	})
	require.NoError(t, err)
	assert.Equal(t, 1, id)
	open := tr.GetOpenPositions()
	require.Len(t, open, 1)
	assert.Equal(t, 1, open[0].Lots)
	assert.Equal(t, 65, open[0].Lots*open[0].LotSize)
	assert.Equal(t, SourceConsensus, open[0].Metadata["source"])
	assert.InDelta(t, 585.0, (open[0].EntryPremium-open[0].StopLoss)*float64(open[0].Lots*open[0].LotSize), 1e-9)

	ev := <-openedCh
	assert.Equal(t, eventbus.EventTradeOpened, ev.Type)
}

func TestPaperEntryLimitsWithShippedConfig(t *testing.T) {
	ctx := context.Background()
	limits := Limits{MaxPerPosition: 6500, MaxRiskPerTrade: 750, MaxConsensus: 3, MaxComposer: 3}
	newTrader := func() *Trader {
		tr := New(newMockPaperStore(), nil, &mockExitEvaluator{decision: exit.ExitDecision{Action: "hold"}}, nil, zerolog.Nop())
		tr.SetLimits(limits)
		return tr
	}
	sig := func(premium, stop float64) storage.OptionsSignal {
		return storage.OptionsSignal{Symbol: "NIFTY", Direction: "CE", Premium: premium, StopLoss: stop, LotSize: 65}
	}

	// premium 30, stop 21: risk 9 x 65 = 585, position 1,950 -> opens.
	tr := newTrader()
	_, err := tr.OpenPosition(ctx, sig(30, 21))
	require.NoError(t, err)

	// premium 120, stop 84: risk 36 x 65 = 2,340 > 750 -> rejected for max_risk_per_trade.
	_, err = newTrader().OpenPosition(ctx, sig(120, 84))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "max_risk_per_trade")
	assert.Contains(t, err.Error(), "2340.00")

	// premium 110, stop 105: risk 5 x 65 = 325 fits, position 110 x 65 = 7,150 > 6,500 -> rejected.
	_, err = newTrader().OpenPosition(ctx, sig(110, 105))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "max_per_position")
	assert.Contains(t, err.Error(), "7150.00")

	// Kill switch active -> rejected, whatever the price.
	killed := newTrader()
	killed.SetKillSwitch(stubKill{active: true, reason: "daily loss"})
	_, err = killed.OpenPosition(ctx, sig(30, 21))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "kill switch")

	// Premium <= 0 and a stop at or above the premium are rejected.
	for _, s := range []storage.OptionsSignal{sig(0, 0), sig(30, 0), sig(30, 30), sig(30, 31)} {
		_, err = newTrader().OpenPosition(ctx, s)
		require.Error(t, err, "%+v", s)
	}
}

func TestPaperEntryLimitsArePerSource(t *testing.T) {
	ctx := context.Background()
	tr := New(newMockPaperStore(), nil, &mockExitEvaluator{decision: exit.ExitDecision{Action: "hold"}}, nil, zerolog.Nop())
	tr.SetLimits(Limits{MaxPerPosition: 6500, MaxRiskPerTrade: 750, MaxConsensus: 3, MaxComposer: 2})
	s := storage.OptionsSignal{Symbol: "NIFTY", Direction: "CE", Premium: 30, StopLoss: 21, LotSize: 65}

	// Generated strategies fill their own two slots ...
	for _, name := range []string{"composer:a", "composer:b"} {
		_, err := tr.Open(ctx, s, name)
		require.NoError(t, err)
	}
	_, err := tr.Open(ctx, s, "composer:c")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "max_concurrent_positions")
	// ... and cannot crowd out the consensus track, which still has all three.
	for i := 0; i < 3; i++ {
		_, err = tr.Open(ctx, s, SourceConsensus)
		require.NoError(t, err)
	}
	_, err = tr.Open(ctx, s, SourceConsensus)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "risk.max_positions")
	assert.Equal(t, 3, tr.OpenCount(false))
	assert.Equal(t, 2, tr.OpenCount(true))
	// The composer source is derived from the signal's reason too.
	assert.Equal(t, "composer:x", SourceOf(storage.OptionsSignal{Reason: "composer:x"}))
	assert.Equal(t, SourceConsensus, SourceOf(storage.OptionsSignal{Reason: "long_buildup"}))
}

func TestMissingLotSizeUsesFallback(t *testing.T) {
	ctx := context.Background()
	tr := New(newMockPaperStore(), nil, &mockExitEvaluator{decision: exit.ExitDecision{Action: "hold"}}, nil, zerolog.Nop())
	tr.SetLimits(Limits{MaxPerPosition: 6500, MaxRiskPerTrade: 750, MaxConsensus: 3, MaxComposer: 3})
	_, err := tr.OpenPosition(ctx, storage.OptionsSignal{Symbol: "BANKNIFTY", Direction: "PE", Premium: 50, StopLoss: 35})
	require.NoError(t, err)
	assert.Equal(t, 30, tr.GetOpenPositions()[0].LotSize) // BANKNIFTY fallback; risk 15 x 30 = 450
}

func TestOnTickAndCloseFeedsLearningAndRisk(t *testing.T) {
	ctx := context.Background()
	bus := eventbus.New(zerolog.Nop())
	defer bus.Close()
	closedCh := bus.Subscribe(eventbus.EventTradeClosed, 4)

	st := newMockPaperStore()
	rm := risk.NewManagerV2(nil, bus, shippedLimits(), zerolog.Nop())
	rm.SetStrategyEdge("options", 0.60, 2.0)

	eval := &mockExitEvaluator{decision: exit.ExitDecision{Action: "hold"}}
	tr := New(st, bus, eval, rm, zerolog.Nop())

	// Open CE position (entry 30, sl 21 -> target 30 + 2 x 9 = 48). Risk 9 x 65 = 585.
	ceID, err := tr.OpenPosition(ctx, storage.OptionsSignal{
		ID: 21, Symbol: "NIFTY", Direction: "CE", Strike: 24500,
		Expiry: time.Now().UTC().Add(48 * time.Hour), Premium: 30, LotSize: 65, StopLoss: 21,
	})
	require.NoError(t, err)

	// Open PE position (entry 100, sl 80 -> target 140). Risk 20 x 30 = 600, position 3,000.
	peID, err := tr.OpenPosition(ctx, storage.OptionsSignal{
		ID: 22, Symbol: "BANKNIFTY", Direction: "PE", Strike: 52000,
		Expiry: time.Now().UTC().Add(48 * time.Hour), Premium: 100, LotSize: 30, StopLoss: 80,
	})
	require.NoError(t, err)

	// Tick CE up to 33 -> positive unrealized PnL: (33 - 30) x 1 lot x 65 = 195.
	tr.OnTick(ctx, "NIFTY", 33.0, 24550.0, 14.0)
	for _, p := range tr.GetOpenPositions() {
		if p.ID == ceID {
			assert.InDelta(t, 195.0, p.UnrealizedPnL, 1e-9)
		}
	}

	// Tick PE down to 90 -> negative unrealized PnL (loss for option buyer): (90 - 100) x 30 = -300.
	tr.OnTick(ctx, "BANKNIFTY", 90.0, 52100.0, 15.0)
	for _, p := range tr.GetOpenPositions() {
		if p.ID == peID {
			assert.InDelta(t, -300.0, p.UnrealizedPnL, 1e-9)
		}
	}

	// Trigger exit_full on NIFTY
	eval.decision = exit.ExitDecision{Action: "exit_full", Reason: "target hit"}
	tr.OnTick(ctx, "NIFTY", 40.0, 24700.0, 14.2)

	ev := <-closedCh
	assert.Equal(t, eventbus.EventTradeClosed, ev.Type)

	// Verify pattern observation recorded: (40 - 30) x 65 = 650.
	require.NotEmpty(t, st.observations)
	assert.Equal(t, "options_paper_trade", st.observations[0].patternType)
	assert.Equal(t, "win", st.observations[0].outcome)
	assert.InDelta(t, 650.0, st.observations[0].pnl, 1e-9)

	// Verify LoadOpenPositions recovers remaining open position from DB into fresh Trader
	tr2 := New(st, bus, eval, rm, zerolog.Nop())
	require.NoError(t, tr2.LoadOpenPositions(ctx))
	openAfterRestart := tr2.GetOpenPositions()
	require.Len(t, openAfterRestart, 1)
	assert.Equal(t, peID, openAfterRestart[0].ID)
}
