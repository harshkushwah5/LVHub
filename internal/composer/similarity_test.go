package composer

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSimilarityChecker(t *testing.T) {
	ctx := context.Background()
	st := newMockAutoStore()
	sim := NewSimilarityChecker(st, 0.80)

	specA := baseSpec(t, "AND",
		mustRaw(t, Rule{Indicator: "mtf_confluence", Operator: "gte", Value: 0.65}),
		mustRaw(t, Rule{Indicator: "mtf_direction", Operator: "eq", Value: "bullish"}),
	)
	specB := baseSpec(t, "AND",
		mustRaw(t, Rule{Indicator: "pcr_oi", Operator: "lt", Value: 0.7}),
		mustRaw(t, Rule{Indicator: "trend_direction", Operator: "eq", Value: "bearish"}),
	)
	specHalf := baseSpec(t, "AND",
		mustRaw(t, Rule{Indicator: "mtf_confluence", Operator: "gte", Value: 0.65}),
		mustRaw(t, Rule{Indicator: "trend_direction", Operator: "eq", Value: "bearish"}),
	)

	assert.InDelta(t, 1.0, sim.Compare(specA, specA), 0.001)
	assert.InDelta(t, 0.0, sim.Compare(specA, specB), 0.001)
	// intersection=1, union=3 -> 0.333...
	assert.InDelta(t, 1.0/3.0, sim.Compare(specA, specHalf), 0.01)

	rawA, _ := json.Marshal(specA)
	_, err := st.InsertGeneratedStrategy(ctx, "strat_a", "a", rawA, nil, "manual")
	require.NoError(t, err)

	isDup, matchID, score, err := sim.CheckDuplicate(ctx, specA)
	require.NoError(t, err)
	assert.True(t, isDup)
	assert.Equal(t, 1, matchID)
	assert.InDelta(t, 1.0, score, 0.001)

	isDupB, _, _, err := sim.CheckDuplicate(ctx, specB)
	require.NoError(t, err)
	assert.False(t, isDupB)
}
