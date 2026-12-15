package composer

import (
	"context"
	"time"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

type mockAutoStore struct {
	*mockComposerStore
	controls       storage.ComposerControls
	generations    []storage.ComposerGeneration
	weekCreated    int
	parentChildren map[int]int
	leaderboard    []storage.StrategyPerformance
	tradesByStrat  map[int][]storage.StrategyTradeOutcome
	overfitAlerts  []storage.OverfitAlert
	attributions   []storage.StrategyAttribution
}

func newMockAutoStore() *mockAutoStore {
	return &mockAutoStore{
		mockComposerStore: newMockComposerStore(),
		controls: storage.ComposerControls{
			AutoGenerationEnabled: true,
			AutoPromotionEnabled:  false,
		},
		parentChildren: make(map[int]int),
		tradesByStrat:  make(map[int][]storage.StrategyTradeOutcome),
	}
}

func (m *mockAutoStore) GetControls(_ context.Context) (*storage.ComposerControls, error) {
	cp := m.controls
	return &cp, nil
}

func (m *mockAutoStore) UpdateControls(_ context.Context, autoGen, autoPromote bool, pausedReason, updatedBy string) error {
	m.controls.AutoGenerationEnabled = autoGen
	m.controls.AutoPromotionEnabled = autoPromote
	m.controls.PausedReason = pausedReason
	m.controls.UpdatedBy = updatedBy
	return nil
}

func (m *mockAutoStore) LogGeneration(_ context.Context, gen storage.ComposerGeneration) error {
	m.generations = append(m.generations, gen)
	m.weekCreated += gen.ChildrenCreated
	return nil
}

func (m *mockAutoStore) GetRecentGenerations(_ context.Context, _ int) ([]storage.ComposerGeneration, error) {
	return m.generations, nil
}

func (m *mockAutoStore) CountGenerationsInRange(_ context.Context, _, _ time.Time) (int, error) {
	return m.weekCreated, nil
}

func (m *mockAutoStore) CountChildrenFromParentInRange(_ context.Context, parentID int, _, _ time.Time) (int, error) {
	return m.parentChildren[parentID], nil
}

func (m *mockAutoStore) GetStrategiesByStatus(_ context.Context, status string) ([]storage.GeneratedStrategy, error) {
	var out []storage.GeneratedStrategy
	for _, s := range m.strategies {
		if s.Status == status {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *mockAutoStore) GetStrategyLeaderboard(_ context.Context, _ time.Time, _ int) ([]storage.StrategyPerformance, error) {
	return m.leaderboard, nil
}

func (m *mockAutoStore) GetPaperPositionsClosedOn(_ context.Context, _ time.Time) ([]storage.PaperPosition, error) {
	return nil, nil
}

func (m *mockAutoStore) GetEvaluationsFiredOn(_ context.Context, _ time.Time) ([]storage.StrategyEvaluation, error) {
	return nil, nil
}

func (m *mockAutoStore) UpsertAttribution(_ context.Context, attr storage.StrategyAttribution) error {
	m.attributions = append(m.attributions, attr)
	return nil
}

func (m *mockAutoStore) GetAttributionRange(_ context.Context, _, _ time.Time) ([]storage.StrategyAttribution, error) {
	return m.attributions, nil
}

func (m *mockAutoStore) GetTradesByStrategy(_ context.Context, strategyID int, _ int) ([]storage.StrategyTradeOutcome, error) {
	return m.tradesByStrat[strategyID], nil
}

func (m *mockAutoStore) LogOverfitAlert(_ context.Context, strategyID int, trainWR, recentWR, divergence float64, action string) error {
	m.overfitAlerts = append(m.overfitAlerts, storage.OverfitAlert{
		StrategyID:    strategyID,
		TrainWinRate:  trainWR,
		RecentWinRate: recentWR,
		DivergencePct: divergence,
		ActionTaken:   action,
	})
	return nil
}

func (m *mockAutoStore) GetOverfitAlerts(_ context.Context, _ int) ([]storage.OverfitAlert, error) {
	return m.overfitAlerts, nil
}
