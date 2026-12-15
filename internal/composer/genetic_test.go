package composer

import (
	"encoding/json"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeneticCrossoverAndAllMutationModes(t *testing.T) {
	st := newMockAutoStore()
	c := New(st, zerolog.Nop())
	g := NewGeneticEngine(c, st, NewSimilarityChecker(st, 0.8), zerolog.Nop())

	parentA := baseSpec(t, "AND",
		mustRaw(t, Rule{Indicator: "mtf_confluence", Operator: "gte", Value: 0.65}),
		mustRaw(t, Rule{Indicator: "mtf_direction", Operator: "eq", Value: "bullish"}),
		mustRaw(t, Rule{Indicator: "pcr_oi", Operator: "gte", Value: 1.0}),
		mustRaw(t, Rule{Indicator: "vix_regime", Operator: "in", Value: []string{"calm", "normal"}}),
	)
	parentA.Name = "parent_a"

	parentB := baseSpec(t, "AND",
		mustRaw(t, Rule{Indicator: "trend_direction", Operator: "eq", Value: "bullish"}),
		mustRaw(t, Rule{Indicator: "market_breadth_ratio", Operator: "gte", Value: 1.2}),
		mustRaw(t, Rule{Indicator: "sentiment_score", Operator: "gt", Value: 0.1}),
	)
	parentB.Name = "parent_b"

	// Crossover produces valid child with AND logic and rules from parents
	child, err := g.Crossover(parentA, parentB, 100.0, 20.0)
	require.NoError(t, err)
	assert.Equal(t, "AND", child.Conditions.Logic)
	assert.GreaterOrEqual(t, len(child.Conditions.Rules), 3)
	require.NoError(t, child.Validate())

	// All 4 mutation modes produce valid specs without mutating original
	origJSON, _ := json.Marshal(parentA)
	for mode := 0; mode < 4; mode++ {
		mut, err := g.MutateWithMode(parentA, mode)
		require.NoError(t, err, "mode %d", mode)
		require.NoError(t, mut.Validate(), "mode %d", mode)
	}
	afterJSON, _ := json.Marshal(parentA)
	assert.JSONEq(t, string(origJSON), string(afterJSON))
}
