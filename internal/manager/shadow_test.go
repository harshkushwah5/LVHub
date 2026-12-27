package manager

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/scorecard"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

type fakeShadowStore struct {
	dayTypes []storage.SessionDayType
	skips    map[string]int
	iv       storage.ATMIVQuote
	exp      *time.Time
	spots    []storage.SpotPoint
}

func (f *fakeShadowStore) UpsertSessionDayType(_ context.Context, d storage.SessionDayType) error {
	f.dayTypes = append(f.dayTypes, d)
	return nil
}
func (f *fakeShadowStore) IncrementShadowSkip(_ context.Context, _, _, reason string) error {
	if f.skips == nil {
		f.skips = map[string]int{}
	}
	f.skips[reason]++
	return nil
}
func (f *fakeShadowStore) NearestNiftyExpiry(_ context.Context, _ string) (*time.Time, error) {
	return f.exp, nil
}
func (f *fakeShadowStore) LatestATMIV(_ context.Context, _ string, _ float64, _ time.Time) (storage.ATMIVQuote, error) {
	return f.iv, nil
}
func (f *fakeShadowStore) CycleSpots(_ context.Context, _ string, _, _ time.Time) ([]storage.SpotPoint, error) {
	return f.spots, nil
}

type fakePredStore struct {
	inserted []storage.AgentPrediction
}

func (f *fakePredStore) InsertAgentPredictions(_ context.Context, rows []storage.AgentPrediction) (int, error) {
	f.inserted = append(f.inserted, rows...)
	return len(rows), nil
}
func (f *fakePredStore) UnscoredAgentPredictions(_ context.Context, _ time.Time) ([]storage.AgentPrediction, error) {
	return nil, nil
}
func (f *fakePredStore) CycleSpots(_ context.Context, _ string, _, _ time.Time) ([]storage.SpotPoint, error) {
	return nil, nil
}
func (f *fakePredStore) UpdateAgentPredictionScore(_ context.Context, _ storage.AgentPrediction) error {
	return nil
}
func (f *fakePredStore) AgentPredictionsSince(_ context.Context, _ time.Time) ([]storage.AgentPrediction, error) {
	return nil, nil
}

func TestShadowMeasurementsCannotReachConsensusOrScoredWeights(t *testing.T) {
	_, inScored := ScoredAgents[scorecard.AgentVolatilityShadow]
	assert.False(t, inScored, "volatility_shadow must never be in ScoredAgents")

	_, dtInScored := ScoredAgents["day_type"]
	assert.False(t, dtInScored, "day_type must never be in ScoredAgents")

	// Even if someone passes a "skill" Line for volatility_shadow, WeightsFromScorecard ignores it.
	weights := WeightsFromScorecard([]scorecard.Line{
		{
			Agent:        scorecard.AgentVolatilityShadow,
			AgentVersion: scorecard.VolatilityShadowVersion,
			Symbol:       "NIFTY",
			Horizon:      scorecard.Horizon30m,
			Verdict:      scorecard.VerdictSkill,
			WilsonLow:    0.90,
		},
	})
	_, hasVol := weights[scorecard.AgentVolatilityShadow]
	assert.False(t, hasVol)
	for agent, w := range weights {
		assert.Zero(t, w, "unexpected weight for %s", agent)
	}

	// ScoreConsensus with only volatility_shadow direction never reaches a decision.
	d := ScoreConsensus(map[string]string{scorecard.AgentVolatilityShadow: "bullish"}, weights)
	assert.False(t, d.Reached)
	assert.Equal(t, "neutral", d.Direction)
}

func TestShadowRecorderSkipsMissingAndStaleIVAndWritesUnknownDayType(t *testing.T) {
	cycleAt := time.Date(2026, 12, 28, 10, 0, 0, 0, shadowIST)
	preds := &fakePredStore{}
	ledger := scorecard.NewLedger(preds)

	// Missing IV -> skip counted, no row written, day_type stored as unknown (no calendar path).
	ss := &fakeShadowStore{iv: storage.ATMIVQuote{Found: false}}
	sr := &shadowRecorder{store: ss, calendarPath: ""}
	sr.recordCycle(context.Background(), cycleAt, 25000, ledger)
	require.Len(t, ss.dayTypes, 1)
	assert.Equal(t, scorecard.DayTypeUnknown, ss.dayTypes[0].DayType)
	assert.Equal(t, 1, ss.skips[scorecard.SkipMissingATMIV])
	assert.Empty(t, preds.inserted)

	// Stale IV (>15 min) -> skip counted, no row written.
	ss.iv = storage.ATMIVQuote{Found: true, IV: 0.14, CapturedAt: cycleAt.Add(-20 * time.Minute)}
	sr.recordCycle(context.Background(), cycleAt.Add(5*time.Minute), 25000, ledger)
	assert.Equal(t, 1, ss.skips[scorecard.SkipStaleATMIV])
	assert.Empty(t, preds.inserted)
	assert.Len(t, ss.dayTypes, 1, "day_type is recorded only once per session")
}
