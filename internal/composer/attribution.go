package composer

import (
	"context"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// AttributionEngine aggregates daily per-strategy P&L and trade counts into strategy_attribution.
type AttributionEngine struct {
	store AutoStorer
	log   zerolog.Logger
}

// NewAttributionEngine constructs an AttributionEngine.
func NewAttributionEngine(store AutoStorer, log zerolog.Logger) *AttributionEngine {
	return &AttributionEngine{store: store, log: log}
}

// RunDaily aggregates per-strategy P&L for date.
func (a *AttributionEngine) RunDaily(ctx context.Context, date time.Time) error {
	positions, err := a.store.GetPaperPositionsClosedOn(ctx, date)
	if err != nil {
		return err
	}

	attributions := make(map[int]*storage.StrategyAttribution)
	for _, pos := range positions {
		sid := extractStrategyID(pos)
		if sid <= 0 {
			continue
		}
		attr, ok := attributions[sid]
		if !ok {
			attr = &storage.StrategyAttribution{StrategyID: sid, Date: date}
			attributions[sid] = attr
		}
		attr.ContributedPnL += pos.RealizedPnL
		attr.ContributedTrades++
	}

	evals, evalsErr := a.store.GetEvaluationsFiredOn(ctx, date)
	if evalsErr != nil {
		a.log.Warn().Err(evalsErr).Msg("get evaluations fired on failed")
	}
	for _, e := range evals {
		if attr, ok := attributions[e.StrategyID]; ok {
			if attr.ContributedTrades == 0 {
				attr.FiredWithoutTrade++
			}
		} else {
			attributions[e.StrategyID] = &storage.StrategyAttribution{
				StrategyID:        e.StrategyID,
				Date:              date,
				FiredWithoutTrade: 1,
			}
		}
	}

	for _, attr := range attributions {
		if err := a.store.UpsertAttribution(ctx, *attr); err != nil {
			a.log.Warn().Err(err).Msg("upsert attribution failed")
		}
	}
	return nil
}

func extractStrategyID(pos storage.PaperPosition) int {
	if pos.Metadata == nil {
		return 0
	}
	switch v := pos.Metadata["strategy_id"].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	}
	return 0
}
