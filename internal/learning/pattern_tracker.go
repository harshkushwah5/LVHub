package learning

import (
	"context"
	"sort"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// TradeResult represents a completed trade flowing back from LVTrade or strategy_results.
type TradeResult struct {
	Strategy  string  `json:"strategy"`
	Symbol    string  `json:"symbol"`
	Timeframe string  `json:"timeframe"`
	Outcome   string  `json:"outcome"` // win or loss
	PnL       float64 `json:"pnl"`
}

// PatternStore abstracts PostgreSQL pattern operations for testability.
type PatternStore interface {
	GetReportsByAgent(ctx context.Context, agentName string, limit int) ([]storage.ResearchReportRow, error)
	InsertPatternObservation(ctx context.Context, patternType string, conditions map[string]any, outcome string, pnl float64) error
	QueryPatterns(ctx context.Context, conditions map[string]any) ([]storage.PatternObservation, error)
}

// PatternTracker records trade conditions and queries JSONB pattern win rates.
type PatternTracker struct {
	store PatternStore
	log   zerolog.Logger
}

// NewPatternTracker constructs a PatternTracker.
func NewPatternTracker(store PatternStore, log zerolog.Logger) *PatternTracker {
	return &PatternTracker{store: store, log: log}
}

// RecordTrade extracts market_trend and options_chain context and stores a pattern_observation.
func (pt *PatternTracker) RecordTrade(ctx context.Context, tr TradeResult) error {
	conditions := map[string]any{
		"strategy":  tr.Strategy,
		"timeframe": tr.Timeframe,
		"symbol":    tr.Symbol,
	}

	if pt.store != nil {
		if trendReps, err := pt.store.GetReportsByAgent(ctx, "market_trend", 1); err == nil && len(trendReps) > 0 {
			conditions["vix_level"] = trendReps[0].Data["india_vix"]
			conditions["trend_direction"] = trendReps[0].Data["regime"]
		}
		if optReps, err := pt.store.GetReportsByAgent(ctx, "options_chain", 1); err == nil && len(optReps) > 0 {
			conditions["pcr"] = optReps[0].Data["oi_pcr"]
			conditions["oi_buildup"] = optReps[0].Data["buildup"]
		}
		outcome := tr.Outcome
		if outcome == "" {
			if tr.PnL > 0 {
				outcome = "win"
			} else {
				outcome = "loss"
			}
		}
		return pt.store.InsertPatternObservation(ctx, tr.Strategy, conditions, outcome, tr.PnL)
	}
	return nil
}

// QueryWinRate queries matching pattern observations via PostgreSQL JSONB @>.
func (pt *PatternTracker) QueryWinRate(ctx context.Context, conditions map[string]any) (float64, int, error) {
	if pt.store == nil {
		return 0, 0, nil
	}
	obs, err := pt.store.QueryPatterns(ctx, conditions)
	if err != nil {
		return 0, 0, err
	}
	if len(obs) == 0 {
		return 0, 0, nil
	}
	var wins int
	for _, o := range obs {
		if o.Outcome == "win" {
			wins++
		}
	}
	return (float64(wins) / float64(len(obs))) * 100.0, len(obs), nil
}

// GetTopPatterns groups observations by pattern_type, filters by minSamples, and sorts by win_rate * avg_pnl DESC.
func (pt *PatternTracker) GetTopPatterns(ctx context.Context, minSamples int) ([]storage.PatternStats, error) {
	if pt.store == nil {
		return nil, nil
	}
	if minSamples <= 0 {
		minSamples = 5
	}
	obs, err := pt.store.QueryPatterns(ctx, map[string]any{})
	if err != nil {
		return nil, err
	}
	type acc struct {
		wins, count int
		sumPnL      float64
	}
	grouped := make(map[string]*acc)
	for _, o := range obs {
		a, ok := grouped[o.PatternType]
		if !ok {
			a = &acc{}
			grouped[o.PatternType] = a
		}
		a.count++
		a.sumPnL += o.PnL
		if o.Outcome == "win" {
			a.wins++
		}
	}
	var out []storage.PatternStats
	for pType, a := range grouped {
		if a.count < minSamples {
			continue
		}
		out = append(out, storage.PatternStats{
			PatternType: pType,
			WinRate:     (float64(a.wins) / float64(a.count)) * 100.0,
			AvgPnL:      a.sumPnL / float64(a.count),
			SampleCount: a.count,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return (out[i].WinRate * out[i].AvgPnL) > (out[j].WinRate * out[j].AvgPnL)
	})
	return out, nil
}
