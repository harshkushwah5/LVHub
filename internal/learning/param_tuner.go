package learning

import (
	"context"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// ParamStore abstracts PostgreSQL param_configs operations for testability.
type ParamStore interface {
	InsertParamConfig(ctx context.Context, strategyName string, params map[string]any) (int, error)
	UpdateParamStats(ctx context.Context, configID int, winRate, avgPnl float64, sampleCount int) error
	GetActiveConfig(ctx context.Context, strategyName string) (*storage.ParamConfig, error)
	GetAllConfigs(ctx context.Context, strategyName string) ([]storage.ParamConfig, error)
	PromoteConfig(ctx context.Context, configID int) error
}

// ParamTuner manages strategy parameter variants and promotes superior configs.
type ParamTuner struct {
	store ParamStore
	log   zerolog.Logger
}

// NewParamTuner constructs a ParamTuner.
func NewParamTuner(store ParamStore, log zerolog.Logger) *ParamTuner {
	return &ParamTuner{store: store, log: log}
}

// RegisterVariant inserts a new param_configs row for a strategy.
func (pt *ParamTuner) RegisterVariant(ctx context.Context, strategyName string, params map[string]any) (int, error) {
	return pt.store.InsertParamConfig(ctx, strategyName, params)
}

// RecordResult updates running win_rate, avg_pnl, and sample_count for configID.
func (pt *ParamTuner) RecordResult(ctx context.Context, strategyName string, configID int, won bool, pnl float64) error {
	all, err := pt.store.GetAllConfigs(ctx, strategyName)
	if err != nil {
		return err
	}
	var cur *storage.ParamConfig
	for i := range all {
		if all[i].ID == configID {
			cur = &all[i]
			break
		}
	}
	oldCnt := 0
	oldAvg := 0.0
	oldWR := 0.0
	if cur != nil {
		oldCnt = cur.SampleCount
		oldAvg = cur.AvgPnL
		oldWR = cur.WinRate
	}
	newCnt := oldCnt + 1
	newAvg := oldAvg + (pnl-oldAvg)/float64(newCnt)
	winVal := 0.0
	if won {
		winVal = 100.0
	}
	newWR := oldWR + (winVal-oldWR)/float64(newCnt)
	return pt.store.UpdateParamStats(ctx, configID, newWR, newAvg, newCnt)
}

// RankAndSelectBest returns the best candidate if it improves over active by >10%.
func RankAndSelectBest(all []storage.ParamConfig, active *storage.ParamConfig, minSamples int) *storage.ParamConfig {
	if minSamples <= 0 {
		minSamples = 30
	}
	var best *storage.ParamConfig
	bestScore := -1e18
	for i := range all {
		c := &all[i]
		if c.SampleCount < minSamples {
			continue
		}
		score := c.WinRate * c.AvgPnL
		if best == nil || score > bestScore {
			best = c
			bestScore = score
		}
	}
	if best == nil {
		return nil
	}
	if active != nil && active.ID == best.ID {
		return nil
	}
	if active != nil {
		activeScore := active.WinRate * active.AvgPnL
		if activeScore > 0 && bestScore <= activeScore*1.10 {
			return nil
		}
	}
	return best
}

// ProposePromotion returns the config EvaluateAndPromote would promote, without promoting it.
// The >10% rule is a heuristic, not a validated edge.
func (pt *ParamTuner) ProposePromotion(ctx context.Context, strategyName string, minSamples int) (*storage.ParamConfig, error) {
	all, err := pt.store.GetAllConfigs(ctx, strategyName)
	if err != nil {
		return nil, err
	}
	active, _ := pt.store.GetActiveConfig(ctx, strategyName)
	return RankAndSelectBest(all, active, minSamples), nil
}

// EvaluateAndPromote checks all variants >= minSamples and promotes the winner if >10% better.
func (pt *ParamTuner) EvaluateAndPromote(ctx context.Context, strategyName string, minSamples int) (*storage.ParamConfig, error) {
	all, err := pt.store.GetAllConfigs(ctx, strategyName)
	if err != nil {
		return nil, err
	}
	active, _ := pt.store.GetActiveConfig(ctx, strategyName)
	best := RankAndSelectBest(all, active, minSamples)
	if best == nil {
		return nil, nil
	}
	if err := pt.store.PromoteConfig(ctx, best.ID); err != nil {
		return nil, err
	}
	best.IsActive = true
	return best, nil
}
