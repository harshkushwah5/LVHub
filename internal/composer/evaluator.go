package composer

import (
	"encoding/json"
	"fmt"
	"math"
)

// StrategySpec is the canonical JSON configuration for a virtual strategy.
type StrategySpec struct {
	SchemaVersion int             `json:"schema_version"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	SymbolFilter  []string        `json:"symbol_filter,omitempty"`
	TimeFilter    *TimeFilter     `json:"time_filter,omitempty"`
	Conditions    ConditionGroup  `json:"conditions"`
	Action        Action          `json:"action"`
	Risk          RiskConstraints `json:"risk"`
}

// TimeFilter restricts strategy evaluation to specific intraday sessions.
type TimeFilter struct {
	Sessions []string `json:"sessions,omitempty"`
	Timezone string   `json:"timezone"`
}

// ConditionGroup combines Rules or nested ConditionGroups with AND/OR logic.
type ConditionGroup struct {
	Logic string            `json:"logic"` // "AND" or "OR"
	Rules []json.RawMessage `json:"rules"`
}

// Rule compares a Primitive indicator against a target Value using Operator.
type Rule struct {
	Indicator string      `json:"indicator"`
	Operator  string      `json:"operator"`
	Value     interface{} `json:"value"`
}

// Action defines the signal emitted when conditions match.
type Action struct {
	Direction                        string  `json:"direction"`
	OptionType                       string  `json:"option_type,omitempty"`
	ConfidenceBase                   float64 `json:"confidence_base"`
	ConfidenceBoostPerExtraCondition float64 `json:"confidence_boost_per_extra_condition"`
}

// RiskConstraints bounds position sizing and SL/target for a strategy.
type RiskConstraints struct {
	MaxPositionSizeMultiplier float64 `json:"max_position_size_multiplier"` // capped at 1.0
	StopLossPct               float64 `json:"stop_loss_pct"`
	TargetRiskMultiple        float64 `json:"target_risk_multiple"`
}

// Validate ensures spec references only known primitives and respects safety caps.
func (s *StrategySpec) Validate() error {
	if s.SchemaVersion != 1 {
		return fmt.Errorf("unsupported schema_version %d", s.SchemaVersion)
	}
	if s.Name == "" || len(s.Name) > 100 {
		return fmt.Errorf("invalid name")
	}
	if s.Risk.MaxPositionSizeMultiplier > 1.0 {
		return fmt.Errorf("max_position_size_multiplier cannot exceed 1.0 (safety cap)")
	}
	if s.Risk.StopLossPct <= 0 || s.Risk.StopLossPct > 50 {
		return fmt.Errorf("stop_loss_pct must be in (0, 50]")
	}
	return validateConditionGroup(s.Conditions)
}

func validateConditionGroup(cg ConditionGroup) error {
	if cg.Logic != "AND" && cg.Logic != "OR" {
		return fmt.Errorf("logic must be AND or OR")
	}
	if len(cg.Rules) == 0 {
		return fmt.Errorf("condition group must contain at least one rule")
	}
	for _, raw := range cg.Rules {
		var r Rule
		if err := json.Unmarshal(raw, &r); err == nil && r.Indicator != "" {
			prim, ok := GetPrimitive(r.Indicator)
			if !ok {
				return fmt.Errorf("unknown indicator: %s", r.Indicator)
			}
			if err := validateRule(r, prim); err != nil {
				return err
			}
			continue
		}
		var nested ConditionGroup
		if err := json.Unmarshal(raw, &nested); err != nil {
			return fmt.Errorf("rule is neither Rule nor ConditionGroup: %w", err)
		}
		if err := validateConditionGroup(nested); err != nil {
			return err
		}
	}
	return nil
}

func validateRule(r Rule, prim *Primitive) error {
	allowedOps := map[string]bool{
		"eq": true, "neq": true, "gt": true, "gte": true,
		"lt": true, "lte": true, "between": true, "in": true, "not_in": true,
	}
	if !allowedOps[r.Operator] {
		return fmt.Errorf("operator %s not allowed", r.Operator)
	}
	if r.Operator == "between" {
		arr, ok := r.Value.([]interface{})
		if !ok || len(arr) != 2 {
			return fmt.Errorf("between operator requires [min, max] array for %s", prim.Name)
		}
		lo, ok1 := toFloatOK(arr[0])
		hi, ok2 := toFloatOK(arr[1])
		if !ok1 || !ok2 || lo > hi {
			return fmt.Errorf("invalid between bounds for %s", prim.Name)
		}
	}
	if r.Operator == "in" || r.Operator == "not_in" {
		if _, ok := r.Value.([]interface{}); !ok {
			return fmt.Errorf("%s operator requires array value for %s", r.Operator, prim.Name)
		}
	}
	return nil
}

// EvalResult holds the outcome of evaluating a StrategySpec against a MarketState.
type EvalResult struct {
	Fired        bool    `json:"fired"`
	Direction    string  `json:"direction"`
	Confidence   float64 `json:"confidence"`
	MatchedRules int     `json:"matched_rules"`
	TotalRules   int     `json:"total_rules"`
	Reason       string  `json:"reason"`
}

// Evaluator runs validated StrategySpecs against a MarketState.
type Evaluator struct{}

// Evaluate checks symbol/time filters and condition rules against state.
func (e *Evaluator) Evaluate(spec StrategySpec, state MarketState) EvalResult {
	if len(spec.SymbolFilter) > 0 && !contains(spec.SymbolFilter, state.Symbol) {
		return EvalResult{Fired: false, Reason: "symbol_filter"}
	}

	if spec.TimeFilter != nil && len(spec.TimeFilter.Sessions) > 0 {
		currentSession, _ := state.Values["session"].(string)
		if currentSession == "" || !contains(spec.TimeFilter.Sessions, currentSession) {
			return EvalResult{Fired: false, Reason: "time_filter"}
		}
	}

	matched, total, ok := evalConditionGroup(spec.Conditions, state)
	if !ok {
		return EvalResult{Fired: false, MatchedRules: matched, TotalRules: total, Reason: "conditions_not_met"}
	}

	confidence := spec.Action.ConfidenceBase
	extraMatches := matched - 1
	if extraMatches > 0 {
		confidence += float64(extraMatches) * spec.Action.ConfidenceBoostPerExtraCondition
	}
	confidence = math.Min(confidence, 1.0)

	return EvalResult{
		Fired:        true,
		Direction:    spec.Action.Direction,
		Confidence:   confidence,
		MatchedRules: matched,
		TotalRules:   total,
		Reason:       "fired",
	}
}

func evalConditionGroup(cg ConditionGroup, state MarketState) (matched, total int, groupOK bool) {
	for _, raw := range cg.Rules {
		var r Rule
		if err := json.Unmarshal(raw, &r); err == nil && r.Indicator != "" {
			total++
			if evalRule(r, state) {
				matched++
			}
			continue
		}
		var nested ConditionGroup
		if err := json.Unmarshal(raw, &nested); err == nil && nested.Logic != "" {
			total++
			_, _, subOK := evalConditionGroup(nested, state)
			if subOK {
				matched++
			}
		}
	}
	switch cg.Logic {
	case "AND":
		groupOK = matched == total && total > 0
	case "OR":
		groupOK = matched > 0
	}
	return matched, total, groupOK
}

func evalRule(r Rule, state MarketState) bool {
	val, ok := state.Values[r.Indicator]
	if !ok {
		return false
	}
	switch r.Operator {
	case "eq":
		return valuesEqual(val, r.Value)
	case "neq":
		return !valuesEqual(val, r.Value)
	case "gt":
		return toFloat(val) > toFloat(r.Value)
	case "gte":
		return toFloat(val) >= toFloat(r.Value)
	case "lt":
		return toFloat(val) < toFloat(r.Value)
	case "lte":
		return toFloat(val) <= toFloat(r.Value)
	case "between":
		arr, ok := r.Value.([]interface{})
		if !ok || len(arr) != 2 {
			return false
		}
		v := toFloat(val)
		return v >= toFloat(arr[0]) && v <= toFloat(arr[1])
	case "in":
		arr, ok := r.Value.([]interface{})
		if !ok {
			return false
		}
		for _, item := range arr {
			if valuesEqual(val, item) {
				return true
			}
		}
		return false
	case "not_in":
		arr, ok := r.Value.([]interface{})
		if !ok {
			return false
		}
		for _, item := range arr {
			if valuesEqual(val, item) {
				return false
			}
		}
		return true
	}
	return false
}

func valuesEqual(a, b interface{}) bool {
	fa, okA := toFloatOK(a)
	fb, okB := toFloatOK(b)
	if okA && okB {
		return fa == fb
	}
	return a == b
}

func toFloat(v interface{}) float64 {
	f, _ := toFloatOK(v)
	return f
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}
