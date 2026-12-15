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
