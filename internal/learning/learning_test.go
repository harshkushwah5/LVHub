package learning

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

type memPatternStore struct {
	obs []storage.PatternObservation
}

func (m *memPatternStore) GetReportsByAgent(ctx context.Context, agentName string, limit int) ([]storage.ResearchReportRow, error) {
	if agentName == "market_trend" {
		return []storage.ResearchReportRow{{Data: map[string]any{"india_vix": 14.0, "regime": "bullish"}}}, nil
	}
	return []storage.ResearchReportRow{{Data: map[string]any{"oi_pcr": 1.25, "buildup": "long_buildup"}}}, nil
}

func (m *memPatternStore) InsertPatternObservation(ctx context.Context, patternType string, conditions map[string]any, outcome string, pnl float64) error {
	m.obs = append(m.obs, storage.PatternObservation{PatternType: patternType, Conditions: conditions, Outcome: outcome, PnL: pnl})
	return nil
}

func (m *memPatternStore) QueryPatterns(ctx context.Context, conditions map[string]any) ([]storage.PatternObservation, error) {
	var out []storage.PatternObservation
	for _, o := range m.obs {
		match := true
		for k, v := range conditions {
			if o.Conditions[k] != v {
				match = false
				break
			}
		}
		if match {
			out = append(out, o)
		}
	}
	return out, nil
}

type memParamStore struct {
	configs []storage.ParamConfig
	nextID  int
}

func (m *memParamStore) InsertParamConfig(ctx context.Context, strategyName string, params map[string]any) (int, error) {
	m.nextID++
	m.configs = append(m.configs, storage.ParamConfig{ID: m.nextID, StrategyName: strategyName, Params: params})
	return m.nextID, nil
}

func (m *memParamStore) UpdateParamStats(ctx context.Context, configID int, winRate, avgPnl float64, sampleCount int) error {
	for i := range m.configs {
		if m.configs[i].ID == configID {
			m.configs[i].WinRate = winRate
			m.configs[i].AvgPnL = avgPnl
			m.configs[i].SampleCount = sampleCount
		}
	}
	return nil
}

func (m *memParamStore) GetActiveConfig(ctx context.Context, strategyName string) (*storage.ParamConfig, error) {
	for i := range m.configs {
		if m.configs[i].StrategyName == strategyName && m.configs[i].IsActive {
			return &m.configs[i], nil
		}
	}
	return nil, nil
}

func (m *memParamStore) GetAllConfigs(ctx context.Context, strategyName string) ([]storage.ParamConfig, error) {
	return m.configs, nil
}

func (m *memParamStore) PromoteConfig(ctx context.Context, configID int) error {
	for i := range m.configs {
		m.configs[i].IsActive = m.configs[i].ID == configID
	}
	return nil
}

func TestPatternTrackerAndParamTunerAndABTester(t *testing.T) {
	ctx := context.Background()
	ps := &memPatternStore{}
	pt := NewPatternTracker(ps, zerolog.Nop())

	for i := 0; i < 6; i++ {
		outcome := "win"
		pnl := 200.0
		if i == 0 {
			outcome = "loss"
			pnl = -50.0
		}
		require.NoError(t, pt.RecordTrade(ctx, TradeResult{Strategy: "orb", Symbol: "NIFTY", Timeframe: "5m", Outcome: outcome, PnL: pnl}))
	}
	wr, cnt, err := pt.QueryWinRate(ctx, map[string]any{"strategy": "orb", "trend_direction": "bullish"})
	require.NoError(t, err)
	assert.Equal(t, 6, cnt)
	assert.Greater(t, wr, 80.0)

	top, err := pt.GetTopPatterns(ctx, 5)
	require.NoError(t, err)
	require.Len(t, top, 1)

	// ParamTuner promotion across 3 configs
	pstore := &memParamStore{}
	tuner := NewParamTuner(pstore, zerolog.Nop())
	id1, _ := tuner.RegisterVariant(ctx, "orb", map[string]any{"period": 10})
	id2, _ := tuner.RegisterVariant(ctx, "orb", map[string]any{"period": 15})
	id3, _ := tuner.RegisterVariant(ctx, "orb", map[string]any{"period": 20})
	require.NoError(t, pstore.PromoteConfig(ctx, id1))
	require.NoError(t, pstore.UpdateParamStats(ctx, id1, 50, 100, 35))
	require.NoError(t, pstore.UpdateParamStats(ctx, id2, 70, 200, 35))
	require.NoError(t, pstore.UpdateParamStats(ctx, id3, 45, 80, 35))

	promoted, err := tuner.EvaluateAndPromote(ctx, "orb", 30)
	require.NoError(t, err)
	require.NotNil(t, promoted)
	assert.Equal(t, id2, promoted.ID)

	// ABTester significance
	a := make([]float64, 55)
	b := make([]float64, 55)
	for i := 0; i < 55; i++ {
		a[i] = 50.0 + float64(i%5)
		b[i] = 250.0 + float64(i%5)
	}
	sigRes := EvaluateSignificance(1, a, b)
	assert.True(t, sigRes.Significant)
	assert.Equal(t, "B", sigRes.Winner)
}
