package composer

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

func TestOverfitDetector(t *testing.T) {
	ctx := context.Background()
	st := newMockAutoStore()

	spec := baseSpec(t, "AND", mustRaw(t, Rule{Indicator: "pcr_oi", Operator: "gt", Value: 1.0}))
	raw, _ := json.Marshal(spec)

	// Strategy 1 (live): first 40 trades 60% WR, last 20 trades 35% WR -> 25pp drop -> demoted
	id1, _ := st.InsertGeneratedStrategy(ctx, "live_overfit", "", raw, nil, "manual")
	_ = st.UpdateStrategyStatus(ctx, id1, "live", "")
	for i := 0; i < 40; i++ {
		pnl := -50.0
		if i < 24 {
			pnl = 100.0
		}
		st.tradesByStrat[id1] = append(st.tradesByStrat[id1], storage.StrategyTradeOutcome{PnL: pnl})
	}
	for i := 0; i < 20; i++ {
		pnl := -50.0
		if i < 7 {
			pnl = 100.0
		}
		st.tradesByStrat[id1] = append(st.tradesByStrat[id1], storage.StrategyTradeOutcome{PnL: pnl})
	}

	// Strategy 2 (live): first 40 trades 55% WR, last 20 trades 50% WR -> 5pp drop -> safe
	id2, _ := st.InsertGeneratedStrategy(ctx, "live_healthy", "", raw, nil, "manual")
	_ = st.UpdateStrategyStatus(ctx, id2, "live", "")
	for i := 0; i < 40; i++ {
		pnl := -50.0
		if i < 22 {
			pnl = 100.0
		}
		st.tradesByStrat[id2] = append(st.tradesByStrat[id2], storage.StrategyTradeOutcome{PnL: pnl})
	}
	for i := 0; i < 20; i++ {
		pnl := -50.0
		if i < 10 {
			pnl = 100.0
		}
		st.tradesByStrat[id2] = append(st.tradesByStrat[id2], storage.StrategyTradeOutcome{PnL: pnl})
	}

	det := NewOverfitDetector(st, 0.20, 60, zerolog.Nop())
	require.NoError(t, det.Scan(ctx))

	s1, _ := st.GetStrategyByID(ctx, id1)
	assert.Equal(t, "paper", s1.Status)
	require.Len(t, st.overfitAlerts, 1)
	assert.Equal(t, "demoted", st.overfitAlerts[0].ActionTaken)

	s2, _ := st.GetStrategyByID(ctx, id2)
	assert.Equal(t, "live", s2.Status)
}
