package composer

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

func baseSpec(t *testing.T, logic string, rules ...json.RawMessage) StrategySpec {
	t.Helper()
	return StrategySpec{
		SchemaVersion: 1,
		Name:          "test_strat",
		Description:   "unit test spec",
		SymbolFilter:  []string{"NIFTY"},
		Conditions:    ConditionGroup{Logic: logic, Rules: rules},
		Action:        Action{Direction: "bullish", OptionType: "CE", ConfidenceBase: 0.7, ConfidenceBoostPerExtraCondition: 0.05},
		Risk:          RiskConstraints{MaxPositionSizeMultiplier: 1.0, StopLossPct: 30, TargetRiskMultiple: 2.0},
	}
}

func TestStrategySpecValidate(t *testing.T) {
	// Unknown indicator -> error
	badInd := baseSpec(t, "AND", mustRaw(t, Rule{Indicator: "does_not_exist", Operator: "eq", Value: 1}))
	require.Error(t, badInd.Validate())

	// MaxPositionSizeMultiplier > 1.0 -> error
	badSize := baseSpec(t, "AND", mustRaw(t, Rule{Indicator: "pcr_oi", Operator: "gte", Value: 1.0}))
	badSize.Risk.MaxPositionSizeMultiplier = 1.5
	require.Error(t, badSize.Validate())

	// Valid spec -> nil
	okSpec := baseSpec(t, "AND", mustRaw(t, Rule{Indicator: "pcr_oi", Operator: "between", Value: []float64{0.9, 1.3}}))
	require.NoError(t, okSpec.Validate())
}

func TestEvaluatorOperatorsAndLogic(t *testing.T) {
	ev := &Evaluator{}
	state := MarketState{
		Symbol:    "NIFTY",
		Timestamp: time.Now().UTC(),
		Values: map[string]interface{}{
			"mtf_confluence":       0.75,
			"mtf_direction":        "bullish",
			"pcr_oi":               1.15,
			"options_oi_buildup":   "long_buildup",
			"vix_regime":           "normal",
			"market_breadth_ratio": 1.4,
			"session":              "morning",
		},
	}

	// AND all match -> fired + confidence boost
	andSpec := baseSpec(t, "AND",
		mustRaw(t, Rule{Indicator: "mtf_confluence", Operator: "gte", Value: 0.65}),
		mustRaw(t, Rule{Indicator: "mtf_direction", Operator: "eq", Value: "bullish"}),
		mustRaw(t, Rule{Indicator: "pcr_oi", Operator: "between", Value: []float64{0.9, 1.3}}),
	)
	res := ev.Evaluate(andSpec, state)
	assert.True(t, res.Fired)
	assert.Equal(t, "bullish", res.Direction)
	assert.InDelta(t, 0.80, res.Confidence, 0.001) // 0.70 + 2*0.05

	// AND one fails -> not fired
	andFail := baseSpec(t, "AND",
		mustRaw(t, Rule{Indicator: "mtf_confluence", Operator: "gte", Value: 0.65}),
		mustRaw(t, Rule{Indicator: "mtf_direction", Operator: "eq", Value: "bearish"}),
	)
	assert.False(t, ev.Evaluate(andFail, state).Fired)

	// OR fires if any match
	orSpec := baseSpec(t, "OR",
		mustRaw(t, Rule{Indicator: "mtf_direction", Operator: "eq", Value: "bearish"}),
		mustRaw(t, Rule{Indicator: "pcr_oi", Operator: "gt", Value: 1.0}),
	)
	assert.True(t, ev.Evaluate(orSpec, state).Fired)

	// Nested ConditionGroup: AND(rule1, OR(rule2, rule3))
	nestedOR := ConditionGroup{
		Logic: "OR",
		Rules: []json.RawMessage{
			mustRaw(t, Rule{Indicator: "vix_regime", Operator: "eq", Value: "panic"}),
			mustRaw(t, Rule{Indicator: "vix_regime", Operator: "in", Value: []string{"calm", "normal"}}),
		},
	}
	nestedSpec := baseSpec(t, "AND",
		mustRaw(t, Rule{Indicator: "mtf_direction", Operator: "neq", Value: "bearish"}),
		mustRaw(t, nestedOR),
	)
	assert.True(t, ev.Evaluate(nestedSpec, state).Fired)

	// Session filter blocks outside listed sessions
	sessionSpec := baseSpec(t, "AND", mustRaw(t, Rule{Indicator: "pcr_oi", Operator: "lt", Value: 2.0}))
	sessionSpec.TimeFilter = &TimeFilter{Sessions: []string{"closing"}, Timezone: "Asia/Kolkata"}
	resSess := ev.Evaluate(sessionSpec, state)
	assert.False(t, resSess.Fired)
	assert.Equal(t, "time_filter", resSess.Reason)

	// Symbol filter blocks outside listed symbols
	symSpec := baseSpec(t, "AND", mustRaw(t, Rule{Indicator: "pcr_oi", Operator: "lte", Value: 2.0}))
	symSpec.SymbolFilter = []string{"BANKNIFTY"}
	resSym := ev.Evaluate(symSpec, state)
	assert.False(t, resSym.Fired)
	assert.Equal(t, "symbol_filter", resSym.Reason)

	// not_in operator
	notInSpec := baseSpec(t, "AND", mustRaw(t, Rule{Indicator: "vix_regime", Operator: "not_in", Value: []string{"elevated", "panic"}}))
	assert.True(t, ev.Evaluate(notInSpec, state).Fired)
}
