package composer

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/audit"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

type mockComposerStore struct {
	mu         sync.Mutex
	nextID     int
	strategies map[int]storage.GeneratedStrategy
	evals      []storage.StrategyEvaluation
	perfByID   map[int]*storage.StrategyPerformance
}

func newMockComposerStore() *mockComposerStore {
	return &mockComposerStore{
		nextID:     1,
		strategies: make(map[int]storage.GeneratedStrategy),
		perfByID:   make(map[int]*storage.StrategyPerformance),
	}
}

func (m *mockComposerStore) GetLatestReports(_ context.Context, _ int) ([]storage.ResearchReportRow, error) {
	return nil, nil
}
func (m *mockComposerStore) GetLatestMTF(_ context.Context, _ string) (*storage.MTFAnalysis, error) {
	return nil, nil
}
func (m *mockComposerStore) GetPCRHistory(_ context.Context, _ string, _ int) ([]float64, error) {
	return nil, nil
}
func (m *mockComposerStore) GetLatestBreadth(_ context.Context) (*storage.MarketBreadth, error) {
	return nil, nil
}
func (m *mockComposerStore) GetCorrelations(_ context.Context) ([]storage.CorrelationData, error) {
	return nil, nil
}

func (m *mockComposerStore) InsertGeneratedStrategy(_ context.Context, name, desc string, spec []byte, parentID *int, createdBy string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextID
	m.nextID++
	m.strategies[id] = storage.GeneratedStrategy{
		ID:          id,
		Name:        name,
		Description: desc,
		Spec:        json.RawMessage(spec),
		ParentID:    parentID,
		Status:      "paper",
		CreatedBy:   createdBy,
		CreatedAt:   time.Now().UTC(),
	}
	return id, nil
}

func (m *mockComposerStore) UpdateStrategyStatus(_ context.Context, id int, status, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.strategies[id]
	s.Status = status
	s.RetireReason = reason
	m.strategies[id] = s
	return nil
}

func (m *mockComposerStore) GetActiveStrategies(_ context.Context) ([]storage.GeneratedStrategy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []storage.GeneratedStrategy
	for _, s := range m.strategies {
		if s.Status == "paper" || s.Status == "live" || s.Status == "recommend_live" {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *mockComposerStore) ListStrategies(_ context.Context, _ string) ([]storage.GeneratedStrategy, error) {
	return m.GetActiveStrategies(context.Background())
}

func (m *mockComposerStore) GetStrategyByID(_ context.Context, id int) (*storage.GeneratedStrategy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.strategies[id]
	if !ok {
		return nil, nil
	}
	return &s, nil
}

func (m *mockComposerStore) GetStrategyByName(_ context.Context, name string) (*storage.GeneratedStrategy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.strategies {
		if s.Name == name {
			cp := s
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *mockComposerStore) RecordEvaluation(_ context.Context, strategyID int, symbol string, state []byte, fired bool, direction string, confidence float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.evals = append(m.evals, storage.StrategyEvaluation{
		StrategyID:  strategyID,
		Symbol:      symbol,
		MarketState: json.RawMessage(state),
		Fired:       fired,
		Direction:   direction,
		Confidence:  confidence,
		EvaluatedAt: time.Now().UTC(),
	})
	return nil
}

func (m *mockComposerStore) GetRecentEvaluations(_ context.Context, strategyID int, limit int) ([]storage.StrategyEvaluation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []storage.StrategyEvaluation
	for _, e := range m.evals {
		if e.StrategyID == strategyID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *mockComposerStore) ComputeAndStorePerformance(_ context.Context, strategyID int, _, _ time.Time) (*storage.StrategyPerformance, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.perfByID[strategyID], nil
}

func (m *mockComposerStore) GetStrategyLeaderboard(_ context.Context, _ time.Time, _ int) ([]storage.StrategyPerformance, error) {
	return nil, nil
}

func TestComposerRegisterMutateEvaluateAndPromote(t *testing.T) {
	ctx := context.Background()
	st := newMockComposerStore()
	c := New(st, zerolog.Nop())

	spec := baseSpec(t, "AND",
		mustRaw(t, Rule{Indicator: "mtf_confluence", Operator: "gte", Value: 0.65}),
		mustRaw(t, Rule{Indicator: "mtf_direction", Operator: "eq", Value: "bullish"}),
	)
	id1, err := c.Register(ctx, spec, "manual", nil)
	require.NoError(t, err)
	assert.Equal(t, 1, id1)

	// MutateFromParent creates a child strategy with parent_id set
	id2, err := c.MutateFromParent(ctx, id1)
	require.NoError(t, err)
	child, err := st.GetStrategyByID(ctx, id2)
	require.NoError(t, err)
	require.NotNil(t, child.ParentID)
	assert.Equal(t, id1, *child.ParentID)

	// EvaluateAll records evaluations and returns fired signals
	state := MarketState{
		Symbol:    "NIFTY",
		Timestamp: time.Now().UTC(),
		Values: map[string]interface{}{
			"mtf_confluence": 0.70,
			"mtf_direction":  "bullish",
		},
	}
	fired, err := c.EvaluateAll(ctx, state)
	require.NoError(t, err)
	assert.NotEmpty(t, fired)
	assert.Len(t, st.evals, 2)

	// Promotion & Retirement tests
	st.perfByID[id1] = &storage.StrategyPerformance{
		StrategyID:    id1,
		PaperTrades:   60,
		Wins:          36, // 60% vs 50% baseline
		Losses:        24,
		WinRate:       0.60,
		BaselineDelta: 0.10,
		PValue:        0.02,
	}
	st.perfByID[id2] = &storage.StrategyPerformance{
		StrategyID:    id2,
		PaperTrades:   60,
		Wins:          21, // 35% vs 50% baseline
		Losses:        39,
		WinRate:       0.35,
		BaselineDelta: -0.15,
		PValue:        0.01,
	}

	prom := NewPromoter(c, st, zerolog.Nop())
	al := audit.NewLogger(nil, zerolog.Nop())
	prom.AttachAudit(al)
	require.NoError(t, prom.Review(ctx))

	s1, _ := st.GetStrategyByID(ctx, id1)
	assert.Equal(t, "recommend_live", s1.Status)
	// Both automatic status changes are in the audit log.
	entries, _ := al.Query(ctx, "", time.Time{}, 10)
	actions := map[string]bool{}
	for _, e := range entries {
		actions[e.Action] = true
		assert.Equal(t, "composer:promoter", e.Actor)
	}
	assert.True(t, actions["composer_retired"])
	assert.True(t, actions["composer_recommend_live"])

	s2, _ := st.GetStrategyByID(ctx, id2)
	assert.Equal(t, "retired", s2.Status)

	// Operator promotes recommend_live -> live
	require.NoError(t, prom.PromoteToLive(ctx, id1))
	s1Live, _ := st.GetStrategyByID(ctx, id1)
	assert.Equal(t, "live", s1Live.Status)
}
