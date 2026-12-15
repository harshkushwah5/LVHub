package composer

import (
	"context"
	"encoding/json"
	"fmt"
)

// SimilarityChecker computes Jaccard similarity between StrategySpecs to prevent monoculture.
type SimilarityChecker struct {
	store     Storer
	threshold float64
}

// NewSimilarityChecker constructs a SimilarityChecker (default threshold 0.80).
func NewSimilarityChecker(store Storer, threshold float64) *SimilarityChecker {
	if threshold <= 0 {
		threshold = 0.80
	}
	return &SimilarityChecker{store: store, threshold: threshold}
}

// Compare computes Jaccard similarity in [0.0, 1.0] between two specs' rules.
func (s *SimilarityChecker) Compare(a, b StrategySpec) float64 {
	setA := ruleSet(flattenRules(a.Conditions))
	setB := ruleSet(flattenRules(b.Conditions))

	intersection := 0
	for k := range setA {
		if setB[k] {
			intersection++
		}
	}
	union := len(setA) + len(setB) - intersection
	if union == 0 {
		return 0
	}
	return float64(intersection) / float64(union)
}

// CheckDuplicate returns true if candidate has similarity >= threshold with any active strategy.
func (s *SimilarityChecker) CheckDuplicate(ctx context.Context, candidate StrategySpec) (bool, int, float64, error) {
	if s.store == nil {
		return false, 0, 0, nil
	}
	actives, err := s.store.GetActiveStrategies(ctx)
	if err != nil {
		return false, 0, 0, err
	}
	for _, strat := range actives {
		var spec StrategySpec
		if err := json.Unmarshal(strat.Spec, &spec); err != nil {
			continue
		}
		sim := s.Compare(candidate, spec)
		if sim >= s.threshold {
			return true, strat.ID, sim, nil
		}
	}
	return false, 0, 0, nil
}

func flattenRules(cg ConditionGroup) []Rule {
	var out []Rule
	for _, raw := range cg.Rules {
		var r Rule
		if err := json.Unmarshal(raw, &r); err == nil && r.Indicator != "" {
			out = append(out, r)
			continue
		}
		var nested ConditionGroup
		if err := json.Unmarshal(raw, &nested); err == nil && nested.Logic != "" {
			out = append(out, flattenRules(nested)...)
		}
	}
	return out
}

func ruleSet(rules []Rule) map[string]bool {
	m := make(map[string]bool, len(rules))
	for _, r := range rules {
		m[fmt.Sprintf("%s:%s:%v", r.Indicator, r.Operator, r.Value)] = true
	}
	return m
}
