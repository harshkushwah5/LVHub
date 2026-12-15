package risk

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
)

func TestKellySizingAndKillSwitchTriggers(t *testing.T) {
	ctx := context.Background()
	bus := eventbus.New(zerolog.Nop())
	defer bus.Close()
	ksCh := bus.Subscribe(eventbus.EventKillSwitch, 4)

	rm := NewManagerV2(nil, bus, config.RiskLimits{MaxCapital: 15000, MaxPerPosition: 6500, DailyLossLimit: 2000}, zerolog.Nop())
	rm.SetStrategyEdge("orb", 0.60, 2.0) // kelly = (0.6*3 - 1)/2 = 0.4 -> quarter kelly = 0.1 * 15000 = 1500

	val := rm.KellyPositionValue("orb")
	assert.InDelta(t, 1500.0, val, 0.01)

	qty, err := rm.CalculatePositionSize(ctx, "orb", 100.0, 80.0)
	require.NoError(t, err)
	assert.Equal(t, 15, qty)

	// Simulate 5 consecutive losses (300 each = 1500 < 2000 daily loss, triggers 5-loss kill switch)
	for i := 0; i < 5; i++ {
		require.NoError(t, rm.UpdateDailyState(ctx, TradeOutcome{PnL: -300}))
	}
	active, reason, err := rm.CheckKillSwitch(ctx)
	require.NoError(t, err)
	assert.True(t, active)
	assert.Contains(t, reason, "consecutive losses")
	ev := <-ksCh
	assert.Equal(t, eventbus.EventKillSwitch, ev.Type)

	// Reset and verify daily loss kill switch
	require.NoError(t, rm.ResetKillSwitch(ctx, "operator reset"))
	require.NoError(t, rm.UpdateDailyState(ctx, TradeOutcome{PnL: -2100}))
	active2, reason2, _ := rm.CheckKillSwitch(ctx)
	assert.True(t, active2)
	assert.Contains(t, reason2, "daily loss")
}

func TestValidateOrderSafetyThrottleTurnoverPriceAndReplay(t *testing.T) {
	ctx := context.Background()
	rm := NewManagerV2(nil, nil, config.RiskLimits{MaxCapital: 15000, MaxPerPosition: 6500, DailyLossLimit: 2000}, zerolog.Nop())

	// 1. Price sanity check (>2% deviation)
	err := rm.ValidateOrderSafety(ctx, 1, "NIFTY", 105.0, 100.0, 99.9, 100.1, 1000)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stale signal price")

	// 2. Illiquid spread check (>0.5% of LTP)
	err = rm.ValidateOrderSafety(ctx, 1, "NIFTY", 100.0, 100.0, 99.0, 100.0, 1000)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "illiquid spread")

	// 3. Valid orders up to 3/min
	require.NoError(t, rm.ValidateOrderSafety(ctx, 101, "NIFTY", 100.0, 100.0, 99.9, 100.1, 5000))
	// Replay of signal_id 101 blocked
	err = rm.ValidateOrderSafety(ctx, 101, "NIFTY", 100.0, 100.0, 99.9, 100.1, 5000)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "replay blocked")

	require.NoError(t, rm.ValidateOrderSafety(ctx, 102, "NIFTY", 100.0, 100.0, 99.9, 100.1, 5000))
	require.NoError(t, rm.ValidateOrderSafety(ctx, 103, "NIFTY", 100.0, 100.0, 99.9, 100.1, 5000))

	// 4th order in same minute blocked by per-minute throttle
	err = rm.ValidateOrderSafety(ctx, 104, "NIFTY", 100.0, 100.0, 99.9, 100.1, 5000)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "per-minute order throttle exceeded")

	// 4. Daily turnover cap (5x capital = 75000) on fresh manager
	rm2 := NewManagerV2(nil, nil, config.RiskLimits{MaxCapital: 15000}, zerolog.Nop())
	require.NoError(t, rm2.ValidateOrderSafety(ctx, 201, "NIFTY", 100.0, 100.0, 99.9, 100.1, 50000))
	err = rm2.ValidateOrderSafety(ctx, 202, "NIFTY", 100.0, 100.0, 99.9, 100.1, 30000)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "daily turnover cap exceeded")
}
