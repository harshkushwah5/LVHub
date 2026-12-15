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

func TestAutoSchedulerControlsBudgetAndWeeklyRetire(t *testing.T) {
	ctx := context.Background()
	st := newMockAutoStore()
	c := New(st, zerolog.Nop())
	sim := NewSimilarityChecker(st, 0.80)
	g := NewGeneticEngine(c, st, sim, zerolog.Nop())
	p := NewPromoter(c, st, zerolog.Nop())
	sched := NewAutoScheduler(g, c, p, st, st, zerolog.Nop())

	spec1 := baseSpec(t, "AND",
		mustRaw(t, Rule{Indicator: "mtf_confluence", Operator: "gte", Value: 0.65}),
		mustRaw(t, Rule{Indicator: "mtf_direction", Operator: "eq", Value: "bullish"}),
		mustRaw(t, Rule{Indicator: "pcr_oi", Operator: "gte", Value: 1.0}),
	)
	raw1, _ := json.Marshal(spec1)
	id1, _ := st.InsertGeneratedStrategy(ctx, "parent_1", "", raw1, nil, "manual")

	spec2 := baseSpec(t, "AND",
		mustRaw(t, Rule{Indicator: "trend_direction", Operator: "eq", Value: "bullish"}),
		mustRaw(t, Rule{Indicator: "market_breadth_ratio", Operator: "gte", Value: 1.2}),
		mustRaw(t, Rule{Indicator: "vix_regime", Operator: "eq", Value: "normal"}),
	)
	raw2, _ := json.Marshal(spec2)
	id2, _ := st.InsertGeneratedStrategy(ctx, "loser_2", "", raw2, nil, "manual")

	st.leaderboard = []storage.StrategyPerformance{
		{StrategyID: id1, PaperTrades: 40, WinRate: 0.65, AvgPnL: 300},
		{StrategyID: id2, PaperTrades: 65, WinRate: 0.35, AvgPnL: -100, BaselineDelta: -0.15},
	}
	st.perfByID[id1] = &st.leaderboard[0]
	st.perfByID[id2] = &st.leaderboard[1]

	// 1. Paused controls -> no generation
	st.controls.AutoGenerationEnabled = false
	require.NoError(t, sched.DailyRun(ctx))
	assert.Empty(t, st.generations)

	// 2. Budget exhausted -> stops
	st.controls.AutoGenerationEnabled = true
	st.weekCreated = 20
	require.NoError(t, sched.DailyRun(ctx))
	assert.Empty(t, st.generations)

	// 3. WeeklyRun retires >=60-trade loser
	st.weekCreated = 0
	require.NoError(t, sched.WeeklyRun(ctx))
	loser, _ := st.GetStrategyByID(ctx, id2)
	assert.Equal(t, "retired", loser.Status)
}
