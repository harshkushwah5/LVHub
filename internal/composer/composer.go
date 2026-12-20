package composer

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/rs/zerolog"
)

// FiredSignal represents a virtual strategy that matched the current MarketState.
type FiredSignal struct {
	StrategyID int          `json:"strategy_id"`
	Status     string       `json:"status"`
	Spec       StrategySpec `json:"spec"`
	Result     EvalResult   `json:"result"`
}

// Composer registers, mutates, and evaluates config-driven virtual strategies.
type Composer struct {
	store     Storer
	eval      *Evaluator
	maxActive int
	log       zerolog.Logger
}

// New constructs a Composer.
func New(store Storer, log zerolog.Logger) *Composer {
	return &Composer{store: store, eval: &Evaluator{}, maxActive: 10, log: log}
}

// SetMaxActive sets the maximum number of active (paper + live + recommend_live) strategies.
func (c *Composer) SetMaxActive(maxActive int) {
	if maxActive > 0 {
		c.maxActive = maxActive
	}
}

// Register validates spec and stores it in generated_strategies with status='paper'.
func (c *Composer) Register(ctx context.Context, spec StrategySpec, createdBy string, parentID *int) (int, error) {
	if err := spec.Validate(); err != nil {
		return 0, fmt.Errorf("spec validation failed: %w", err)
	}
	if c.maxActive > 0 {
		actives, err := c.store.GetActiveStrategies(ctx)
		if err == nil && len(actives) >= c.maxActive {
			return 0, fmt.Errorf("active strategy cap reached (%d)", c.maxActive)
		}
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return 0, err
	}
	return c.store.InsertGeneratedStrategy(ctx, spec.Name, spec.Description, raw, parentID, createdBy)
}

// MutateFromParent creates a new strategy by adjusting one numeric threshold ±10%.
func (c *Composer) MutateFromParent(ctx context.Context, parentID int) (int, error) {
	parent, err := c.store.GetStrategyByID(ctx, parentID)
	if err != nil {
		return 0, err
	}
	if parent == nil {
		return 0, fmt.Errorf("parent strategy %d not found", parentID)
	}
	var spec StrategySpec
	if err := json.Unmarshal(parent.Spec, &spec); err != nil {
		return 0, err
	}

	mutated := mutateOneThreshold(spec)
	mutated.Name = fmt.Sprintf("%s_mut_%d", spec.Name, time.Now().UnixNano()%100000)
	mutated.Description = fmt.Sprintf("Mutation of %s", spec.Name)

	return c.Register(ctx, mutated, "composer", &parentID)
}

// EvaluateAll runs every active strategy against state, records evaluations, and returns fired signals.
func (c *Composer) EvaluateAll(ctx context.Context, state MarketState) ([]FiredSignal, error) {
	strategies, err := c.store.GetActiveStrategies(ctx)
	if err != nil {
		return nil, err
	}

	var fired []FiredSignal
	stateJSON, _ := json.Marshal(state.Values) // plain data: Marshal cannot fail

	for _, strat := range strategies {
		var spec StrategySpec
		if err := json.Unmarshal(strat.Spec, &spec); err != nil {
			c.log.Error().Err(err).Int("strategy_id", strat.ID).Msg("invalid spec, skipping")
			continue
		}
		res := c.eval.Evaluate(spec, state)
		if err := c.store.RecordEvaluation(ctx, strat.ID, state.Symbol, stateJSON, res.Fired, res.Direction, res.Confidence); err != nil {
			c.log.Warn().Err(err).Msg("record evaluation failed")
		}
		if res.Fired {
			fired = append(fired, FiredSignal{
				StrategyID: strat.ID,
				Status:     strat.Status,
				Spec:       spec,
				Result:     res,
			})
		}
	}
	return fired, nil
}

func mutateOneThreshold(spec StrategySpec) StrategySpec {
	rules := make([]json.RawMessage, len(spec.Conditions.Rules))
	copy(rules, spec.Conditions.Rules)

	for i, raw := range rules {
		var r Rule
		if err := json.Unmarshal(raw, &r); err != nil || r.Indicator == "" {
			continue
		}
		prim, ok := GetPrimitive(r.Indicator)
		if !ok || prim.Type != TypeFloat {
			continue
		}
		if v, ok := toFloatOK(r.Value); ok {
			shifted := v * 1.10
			if shifted == v {
				shifted = v + 0.05
			}
			if prim.Range[1] > prim.Range[0] {
				shifted = math.Max(prim.Range[0], math.Min(prim.Range[1], shifted))
			}
			r.Value = math.Round(shifted*1000) / 1000
			if b, err := json.Marshal(r); err == nil {
				rules[i] = b
			}
			break
		}
	}
	spec.Conditions.Rules = rules
	return spec
}
