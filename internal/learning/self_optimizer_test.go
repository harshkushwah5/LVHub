package learning

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// memLearningStore hands out each closed position once, as the real claim query does.
type memLearningStore struct {
	closed  []storage.PaperPosition
	claimed map[int]bool
	tests   []storage.ABTest
}

func (m *memLearningStore) ClaimClosedPaperPositionsForLearning(_ context.Context, limit int) ([]storage.PaperPosition, error) {
	if m.claimed == nil {
		m.claimed = map[int]bool{}
	}
	var out []storage.PaperPosition
	for _, p := range m.closed {
		if !m.claimed[p.ID] && len(out) < limit {
			m.claimed[p.ID] = true
			out = append(out, p)
		}
	}
	return out, nil
}

func (m *memLearningStore) GetRunningTests(context.Context) ([]storage.ABTest, error) {
	return m.tests, nil
}

type memABStore struct{ ended []int }

func (m *memABStore) CreateABTest(context.Context, string, map[string]any, map[string]any) (int, error) {
	return 1, nil
}
func (m *memABStore) RecordABResult(context.Context, int, string, bool, float64) error { return nil }
func (m *memABStore) GetRunningTests(context.Context) ([]storage.ABTest, error)        { return nil, nil }
func (m *memABStore) EndTest(_ context.Context, id int, _ string) error {
	m.ended = append(m.ended, id)
	return nil
}

type recSend struct{ msgs []string }

func (r *recSend) SendMessage(_ context.Context, _, text string) error {
	r.msgs = append(r.msgs, text)
	return nil
}

func TestDailyCycleProposesAndAppliesNothing(t *testing.T) {
	ctx := context.Background()
	ls := &memLearningStore{
		closed: []storage.PaperPosition{
			{ID: 1, Symbol: "NIFTY", RealizedPnL: 300, Status: "closed_target", Metadata: map[string]interface{}{"source": "consensus"}},
			{ID: 2, Symbol: "NIFTY", RealizedPnL: -150, Status: "closed_sl", Metadata: map[string]interface{}{"source": "composer:7"}},
		},
		tests: []storage.ABTest{{ID: 9, TestName: "orb-period"}},
	}
	pstore := &memParamStore{}
	tuner := NewParamTuner(pstore, zerolog.Nop())
	id1, _ := tuner.RegisterVariant(ctx, "orb", map[string]any{"period": 10})
	id2, _ := tuner.RegisterVariant(ctx, "orb", map[string]any{"period": 15})
	require.NoError(t, pstore.PromoteConfig(ctx, id1))
	require.NoError(t, pstore.UpdateParamStats(ctx, id1, 50, 100, 35))
	require.NoError(t, pstore.UpdateParamStats(ctx, id2, 70, 200, 35))

	ab := &memABStore{}
	tester := NewABTester(ab, tuner, zerolog.Nop())
	for i := 0; i < 55; i++ {
		require.NoError(t, tester.RecordOutcome(ctx, 9, "A", false, 50+float64(i%5)))
		require.NoError(t, tester.RecordOutcome(ctx, 9, "B", true, 250+float64(i%5)))
	}

	send := &recSend{}
	so := NewSelfOptimizer(NewPatternTracker(&memPatternStore{}, zerolog.Nop()), tuner, tester, send, "chat", ls, zerolog.Nop())
	require.NoError(t, so.RunDailyCycle(ctx))

	require.Len(t, send.msgs, 1)
	msg := send.msgs[0]
	assert.Contains(t, msg, "nothing was applied")
	assert.Contains(t, msg, "Closed paper positions learned: 2")
	assert.Contains(t, msg, "orb: promote config #2")
	assert.Contains(t, msg, "orb-period: variant B wins")

	// Nothing was applied: config #1 is still active and the A/B test was not ended.
	active, _ := pstore.GetActiveConfig(ctx, "orb")
	require.NotNil(t, active)
	assert.Equal(t, id1, active.ID)
	assert.Empty(t, ab.ended)

	// Each closed position is learned once: a second run sees none.
	assert.Equal(t, 0, so.Review(ctx).PositionsLearned)
}

func TestPositionStrategy(t *testing.T) {
	assert.Equal(t, "composer:7", positionStrategy(storage.PaperPosition{Metadata: map[string]interface{}{"source": "composer:7"}}))
	assert.Equal(t, "orb", positionStrategy(storage.PaperPosition{Metadata: map[string]interface{}{"strategy": "orb", "source": "consensus"}}))
	assert.Equal(t, "consensus", positionStrategy(storage.PaperPosition{}))
}
