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

func TestOpenPositionHappyAndRejects(t *testing.T) {
	ctx := context.Background()
	bus := eventbus.New(zerolog.Nop())
	defer bus.Close()
	openedCh := bus.Subscribe(eventbus.EventTradeOpened, 4)

	st := newMockPaperStore()
	rm := risk.NewManagerV2(nil, bus, config.RiskLimits{MaxCapital: 15000, MaxPerPosition: 6500, DailyLossLimit: 2000}, zerolog.Nop())
	rm.SetStrategyEdge("options", 0.60, 2.0)

	tr := New(st, bus, &mockExitEvaluator{decision: exit.ExitDecision{Action: "hold"}}, rm, zerolog.Nop())

	// 1. Reject WAIT signal
	_, err := tr.OpenPosition(ctx, storage.OptionsSignal{Symbol: "NIFTY", Direction: "WAIT", Premium: 100, StopLoss: 70})
	require.Error(t, err)

	// 2. Reject when risk sizing returns 0 qty (negative Kelly edge)
	rmZero := risk.NewManagerV2(nil, bus, config.RiskLimits{MaxCapital: 15000, MaxPerPosition: 6500, DailyLossLimit: 2000}, zerolog.Nop())
	rmZero.SetStrategyEdge("options", 0.20, 1.0)
	trZero := New(st, bus, &mockExitEvaluator{decision: exit.ExitDecision{Action: "hold"}}, rmZero, zerolog.Nop())
	_, err = trZero.OpenPosition(ctx, storage.OptionsSignal{Symbol: "NIFTY", Direction: "CE", Premium: 100, StopLoss: 80})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "zero quantity")

	// 3. Happy path
	id, err := tr.OpenPosition(ctx, storage.OptionsSignal{
		ID:         11,
		Symbol:     "NIFTY",
		Direction:  "CE",
		Strike:     24500,
		Expiry:     time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC),
		Premium:    100,
		LotSize:    75,
		StopLoss:   80,
		Confidence: 75,
		Reason:     "long_buildup",
	})
	require.NoError(t, err)
	assert.Equal(t, 1, id)
	assert.Len(t, tr.GetOpenPositions(), 1)

	ev := <-openedCh
	assert.Equal(t, eventbus.EventTradeOpened, ev.Type)
}

func TestOnTickAndCloseFeedsLearningAndRisk(t *testing.T) {
	ctx := context.Background()
	bus := eventbus.New(zerolog.Nop())
	defer bus.Close()
	closedCh := bus.Subscribe(eventbus.EventTradeClosed, 4)

	st := newMockPaperStore()
	rm := risk.NewManagerV2(nil, bus, config.RiskLimits{MaxCapital: 15000, MaxPerPosition: 6500, DailyLossLimit: 2000}, zerolog.Nop())
	rm.SetStrategyEdge("options", 0.60, 2.0)

	eval := &mockExitEvaluator{decision: exit.ExitDecision{Action: "hold"}}
	tr := New(st, bus, eval, rm, zerolog.Nop())

	// Open CE position (entry=100, sl=80 -> target=140)
	ceID, err := tr.OpenPosition(ctx, storage.OptionsSignal{
		ID: 21, Symbol: "NIFTY", Direction: "CE", Strike: 24500,
		Expiry: time.Now().UTC().Add(48 * time.Hour), Premium: 100, LotSize: 75, StopLoss: 80,
	})
	require.NoError(t, err)

	// Open PE position (entry=100, sl=80 -> target=140)
	peID, err := tr.OpenPosition(ctx, storage.OptionsSignal{
		ID: 22, Symbol: "BANKNIFTY", Direction: "PE", Strike: 52000,
		Expiry: time.Now().UTC().Add(48 * time.Hour), Premium: 100, LotSize: 15, StopLoss: 80,
	})
	require.NoError(t, err)

	// Tick CE up to 110 -> positive unrealized PnL
	tr.OnTick(ctx, "NIFTY", 110.0, 24550.0, 14.0)
	for _, p := range tr.GetOpenPositions() {
		if p.ID == ceID {
			assert.Greater(t, p.UnrealizedPnL, 0.0)
		}
	}

	// Tick PE down to 90 -> negative unrealized PnL (loss for option buyer)
	tr.OnTick(ctx, "BANKNIFTY", 90.0, 52100.0, 15.0)
	for _, p := range tr.GetOpenPositions() {
		if p.ID == peID {
			assert.Less(t, p.UnrealizedPnL, 0.0)
		}
	}

	// Trigger exit_full on NIFTY
	eval.decision = exit.ExitDecision{Action: "exit_full", Reason: "target hit"}
	tr.OnTick(ctx, "NIFTY", 140.0, 24700.0, 14.2)

	ev := <-closedCh
	assert.Equal(t, eventbus.EventTradeClosed, ev.Type)

	// Verify pattern observation recorded
	require.NotEmpty(t, st.observations)
	assert.Equal(t, "options_paper_trade", st.observations[0].patternType)
	assert.Equal(t, "win", st.observations[0].outcome)
	assert.Greater(t, st.observations[0].pnl, 0.0)

	// Verify LoadOpenPositions recovers remaining open position from DB into fresh Trader
	tr2 := New(st, bus, eval, rm, zerolog.Nop())
	require.NoError(t, tr2.LoadOpenPositions(ctx))
	openAfterRestart := tr2.GetOpenPositions()
	require.Len(t, openAfterRestart, 1)
	assert.Equal(t, peID, openAfterRestart[0].ID)
}
