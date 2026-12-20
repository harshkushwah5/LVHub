package composer

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// GeneticEngine performs crossover and 4-mode mutation on StrategySpecs.
type GeneticEngine struct {
	composer      *Composer
	store         AutoStorer
	similarity    *SimilarityChecker
	maxPerWeek    int
	maxPerParent  int
	crossoverProb float64
	log           zerolog.Logger
	rng           *rand.Rand
}

// NewGeneticEngine constructs a GeneticEngine.
func NewGeneticEngine(c *Composer, s AutoStorer, sim *SimilarityChecker, log zerolog.Logger) *GeneticEngine {
	return &GeneticEngine{
		composer:      c,
		store:         s,
		similarity:    sim,
		log:           log,
		maxPerWeek:    20,
		maxPerParent:  3,
		crossoverProb: 0.70,
		rng:           rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

// Configure sets weekly/per-parent caps and crossover probability.
func (g *GeneticEngine) Configure(maxPerWeek, maxPerParent int, crossoverProb float64) {
	if maxPerWeek > 0 {
		g.maxPerWeek = maxPerWeek
	}
	if maxPerParent > 0 {
		g.maxPerParent = maxPerParent
	}
	if crossoverProb > 0 && crossoverProb <= 1.0 {
		g.crossoverProb = crossoverProb
	}
}

// Crossover combines rules from two parent specs, biased toward the higher-scoring parent.
func (g *GeneticEngine) Crossover(parentA, parentB StrategySpec, scoreA, scoreB float64) (StrategySpec, error) {
	child := StrategySpec{
		SchemaVersion: 1,
		Name:          fmt.Sprintf("x_%s_%s_%d", shortName(parentA.Name), shortName(parentB.Name), time.Now().UnixNano()%100000),
		Description:   fmt.Sprintf("Crossover of %s and %s", parentA.Name, parentB.Name),
	}
	if scoreA >= scoreB {
		child.Action = parentA.Action
		child.Risk = parentA.Risk
		child.SymbolFilter = append([]string(nil), parentA.SymbolFilter...)
		if parentA.TimeFilter != nil {
			tf := *parentA.TimeFilter
			child.TimeFilter = &tf
		}
	} else {
		child.Action = parentB.Action
		child.Risk = parentB.Risk
		child.SymbolFilter = append([]string(nil), parentB.SymbolFilter...)
		if parentB.TimeFilter != nil {
			tf := *parentB.TimeFilter
			child.TimeFilter = &tf
		}
	}
	if child.Risk.MaxPositionSizeMultiplier > 1.0 {
		child.Risk.MaxPositionSizeMultiplier = 1.0
	}
	if child.Risk.StopLossPct <= 0 || child.Risk.StopLossPct > 50 {
		child.Risk.StopLossPct = 30
	}

	allRules := make([]json.RawMessage, 0, len(parentA.Conditions.Rules)+len(parentB.Conditions.Rules))
	allRules = append(allRules, parentA.Conditions.Rules...)
	allRules = append(allRules, parentB.Conditions.Rules...)

	targetCount := 3 + g.rng.Intn(4)
	if targetCount > len(allRules) {
		targetCount = len(allRules)
	}
	selected := g.weightedSample(allRules, targetCount, parentA.Conditions.Rules, scoreA, scoreB)
	child.Conditions = ConditionGroup{Logic: "AND", Rules: selected}

	if err := child.Validate(); err != nil {
		return StrategySpec{}, fmt.Errorf("invalid crossover child: %w", err)
	}
	return child, nil
}

// Mutate applies one of 4 mutation modes (shift threshold, add condition, remove condition, swap operator).
func (g *GeneticEngine) Mutate(parent StrategySpec, _ float64) (StrategySpec, error) {
	return g.MutateWithMode(parent, g.rng.Intn(4))
}

// MutateWithMode applies a specific mutation mode (0=shift, 1=add, 2=remove, 3=swap).
func (g *GeneticEngine) MutateWithMode(parent StrategySpec, mode int) (StrategySpec, error) {
	child := deepCopySpec(parent)
	child.Name = fmt.Sprintf("m_%s_%d", shortName(parent.Name), time.Now().UnixNano()%100000)
	child.Description = fmt.Sprintf("Mutation of %s", parent.Name)

	switch mode {
	case 0:
		child = shiftThreshold(child, g.rng)
	case 1:
		child = addCondition(child, g.rng)
	case 2:
		if len(child.Conditions.Rules) > 3 {
			child = removeCondition(child, g.rng)
		} else {
			child = shiftThreshold(child, g.rng)
		}
	case 3:
		child = swapOperator(child, g.rng)
	}

	if err := child.Validate(); err != nil {
		return StrategySpec{}, fmt.Errorf("invalid mutation child: %w", err)
	}
	return child, nil
}

func (g *GeneticEngine) weightedSample(pool []json.RawMessage, n int, parentARules []json.RawMessage, scoreA, scoreB float64) []json.RawMessage {
	if n <= 0 || len(pool) == 0 {
		return nil
	}
	inA := make(map[string]bool, len(parentARules))
	for _, r := range parentARules {
		inA[string(r)] = true
	}
	if scoreA < 0 {
		scoreA = 0
	}
	if scoreB < 0 {
		scoreB = 0
	}
	wA, wB := 1.0, 1.0
	if scoreA+scoreB > 0 {
		wA = 0.5 + scoreA/(scoreA+scoreB)
		wB = 0.5 + scoreB/(scoreA+scoreB)
	}

	type item struct {
		raw    json.RawMessage
		weight float64
	}
	items := make([]item, 0, len(pool))
	seen := make(map[string]bool, len(pool))
	for _, r := range pool {
		k := string(r)
		if seen[k] {
			continue
		}
		seen[k] = true
		w := wB
		if inA[k] {
			w = wA
		}
		items = append(items, item{raw: append(json.RawMessage(nil), r...), weight: w})
	}
	if n > len(items) {
		n = len(items)
	}

	out := make([]json.RawMessage, 0, n)
	for len(out) < n && len(items) > 0 {
		var totalW float64
		for _, it := range items {
			totalW += it.weight
		}
		pick := g.rng.Float64() * totalW
		idx := 0
		var acc float64
		for i, it := range items {
			acc += it.weight
			if acc >= pick {
				idx = i
				break
			}
		}
		out = append(out, items[idx].raw)
		items = append(items[:idx], items[idx+1:]...)
	}
	return out
}

func deepCopySpec(spec StrategySpec) StrategySpec {
	raw, _ := json.Marshal(spec) // plain data: Marshal cannot fail
	var cp StrategySpec
	_ = json.Unmarshal(raw, &cp) // bytes Marshal just produced from the same type
	return cp
}

func shortName(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func shiftThreshold(spec StrategySpec, rng *rand.Rand) StrategySpec {
	for i, raw := range spec.Conditions.Rules {
		var r Rule
		if err := json.Unmarshal(raw, &r); err != nil || r.Indicator == "" {
			continue
		}
		prim, ok := GetPrimitive(r.Indicator)
		if !ok || prim.Type != TypeFloat {
			continue
		}
		if v, ok := toFloatOK(r.Value); ok {
			factor := 1.10 + rng.Float64()*0.10
			if rng.Intn(2) == 0 {
				factor = 0.80 + rng.Float64()*0.10
			}
			nv := v * factor
			if prim.Range[1] > prim.Range[0] {
				nv = math.Max(prim.Range[0], math.Min(prim.Range[1], nv))
			}
			r.Value = math.Round(nv*1000) / 1000
			if b, err := json.Marshal(r); err == nil {
				spec.Conditions.Rules[i] = b
			}
			break
		}
	}
	return spec
}

func addCondition(spec StrategySpec, rng *rand.Rand) StrategySpec {
	existing := make(map[string]bool)
	for _, raw := range spec.Conditions.Rules {
		var r Rule
		if err := json.Unmarshal(raw, &r); err == nil && r.Indicator != "" {
			existing[r.Indicator] = true
		}
	}
	var candidates []Primitive
	for _, p := range Primitives {
		if !existing[p.Name] {
			candidates = append(candidates, p)
		}
	}
	if len(candidates) == 0 {
		return shiftThreshold(spec, rng)
	}
	prim := candidates[rng.Intn(len(candidates))]
	var r Rule
	switch prim.Type {
	case TypeFloat:
		mid := (prim.Range[0] + prim.Range[1]) / 2.0
		op := "gte"
		if rng.Intn(2) == 0 {
			op = "lte"
		}
		r = Rule{Indicator: prim.Name, Operator: op, Value: math.Round(mid*100) / 100}
	case TypeString:
		val := "normal"
		if len(prim.Enum) > 0 {
			val = prim.Enum[rng.Intn(len(prim.Enum))]
		}
		r = Rule{Indicator: prim.Name, Operator: "eq", Value: val}
	case TypeBool:
		r = Rule{Indicator: prim.Name, Operator: "eq", Value: true}
	}
	if b, err := json.Marshal(r); err == nil {
		spec.Conditions.Rules = append(spec.Conditions.Rules, b)
	}
	return spec
}

func removeCondition(spec StrategySpec, rng *rand.Rand) StrategySpec {
	if len(spec.Conditions.Rules) <= 3 {
		return spec
	}
	idx := rng.Intn(len(spec.Conditions.Rules))
	spec.Conditions.Rules = append(spec.Conditions.Rules[:idx], spec.Conditions.Rules[idx+1:]...)
	return spec
}

func swapOperator(spec StrategySpec, _ *rand.Rand) StrategySpec {
	swaps := map[string]string{
		"gt":  "gte",
		"gte": "gt",
		"lt":  "lte",
		"lte": "lt",
		"eq":  "neq",
		"neq": "eq",
	}
	for i, raw := range spec.Conditions.Rules {
		var r Rule
		if err := json.Unmarshal(raw, &r); err != nil || r.Indicator == "" {
			continue
		}
		if nextOp, ok := swaps[r.Operator]; ok {
			r.Operator = nextOp
			if b, err := json.Marshal(r); err == nil {
				spec.Conditions.Rules[i] = b
			}
			break
		}
		if r.Operator == "between" {
			if arr, ok := r.Value.([]any); ok && len(arr) == 2 {
				lo, _ := toFloatOK(arr[0])
				hi, _ := toFloatOK(arr[1])
				r.Operator = "gte"
				r.Value = math.Round(((lo+hi)/2.0)*1000) / 1000
				if b, err := json.Marshal(r); err == nil {
					spec.Conditions.Rules[i] = b
				}
				break
			}
		}
	}
	return spec
}

// fitness computes parent fitness: win_rate * avg_pnl * min(1, sqrt(trades/50)).
func fitness(perf *storage.StrategyPerformance) float64 {
	if perf == nil || perf.PaperTrades < 20 {
		return 0
	}
	sampleFactor := math.Sqrt(float64(perf.PaperTrades) / 50.0)
	if sampleFactor > 1.0 {
		sampleFactor = 1.0
	}
	return perf.WinRate * perf.AvgPnL * sampleFactor
}
