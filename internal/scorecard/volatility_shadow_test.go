package scorecard

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

func TestImpliedMove30mFixedInputs(t *testing.T) {
	// spot=25000, atmIV=0.14 -> 25000 * 0.14 * sqrt(30 / (252 * 375))
	got := ImpliedMove30m(25000, 0.14)
	want := 25000.0 * 0.14 * math.Sqrt(30.0/(252.0*375.0))
	assert.InDelta(t, want, got, 1e-9)
	assert.InDelta(t, 62.36095644623235, got, 1e-6)

	assert.Equal(t, 0.0, ImpliedMove30m(0, 0.14))
	assert.Equal(t, 0.0, ImpliedMove30m(25000, 0))
}

func TestEWMAMeanHalfLife6(t *testing.T) {
	// Constant series returns the constant.
	constVals := []float64{50, 50, 50, 50}
	assert.InDelta(t, 50.0, EWMAMean(constVals, 6.0), 1e-9)

	// Two points separated by 6 periods: older has weight 0.5, newest has weight 1.0.
	// Series length 7: index 0 has age 6 (w=0.5), index 6 has age 0 (w=1.0).
	vals := []float64{10, 0, 0, 0, 0, 0, 40}
	decay := math.Pow(0.5, 1.0/6.0)
	var num, den float64
	w := 1.0
	for i := len(vals) - 1; i >= 0; i-- {
		num += w * vals[i]
		den += w
		w *= decay
	}
	assert.InDelta(t, num/den, EWMAMean(vals, 6.0), 1e-9)
	assert.Equal(t, 0.0, EWMAMean(nil, 6.0))
}

func TestPredictVolatilityShadowFixedInputs(t *testing.T) {
	// Implied move for spot=25000, IV=0.14 is ~62.36.
	pred, imp, fc := PredictVolatilityShadow(25000, 0.14, []float64{80, 80, 80})
	assert.Equal(t, VolPredLarger, pred)
	assert.InDelta(t, 62.360956, imp, 1e-5)
	assert.InDelta(t, 80.0, fc, 1e-9)

	pred2, _, fc2 := PredictVolatilityShadow(25000, 0.14, []float64{40, 40, 40})
	assert.Equal(t, VolPredSmaller, pred2)
	assert.InDelta(t, 40.0, fc2, 1e-9)

	// Equal forecast and implied -> "smaller" (strictly above required for "larger").
	predEq, _, _ := PredictVolatilityShadow(25000, 0.14, []float64{imp})
	assert.Equal(t, VolPredSmaller, predEq)
}

func TestCompleted30mMovesExcludesCurrentBlockAndCapsAt20(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 30, 0, 0, ist)
	var spots []storage.SpotPoint
	// Two blocks completed before 10:35 IST: 09:30-09:59 (move 20) and 10:00-10:29 (move 45).
	spots = append(spots,
		storage.SpotPoint{CycleAt: base, Spot: 25000},
		storage.SpotPoint{CycleAt: base.Add(25 * time.Minute), Spot: 25020},
		storage.SpotPoint{CycleAt: base.Add(30 * time.Minute), Spot: 25020},
		storage.SpotPoint{CycleAt: base.Add(55 * time.Minute), Spot: 24975},
		// Current block 10:30-10:59 must be excluded when now = 10:35.
		storage.SpotPoint{CycleAt: base.Add(60 * time.Minute), Spot: 24975},
		storage.SpotPoint{CycleAt: base.Add(64 * time.Minute), Spot: 25999},
	)
	got := Completed30mMoves(spots, base.Add(65*time.Minute), 20)
	require.Equal(t, []float64{20, 45}, got)
}

func TestScoreAndSummariseVolatilityWithBaselines(t *testing.T) {
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, ist)
	s0 := 25000.0
	row1 := storage.AgentPrediction{
		CycleAt: t0, Agent: AgentVolatilityShadow, AgentVersion: VolatilityShadowVersion,
		Symbol: "NIFTY", Direction: VolPredLarger, Spot: &s0,
		Details: map[string]any{"implied_move": 50.0, "prev_period_outcome": VolPredLarger},
	}
	// Move is +70 (>50) -> larger -> row1 correct, always+ hits, prev hits.
	changed := ScoreRow(&row1, t0.Add(35*time.Minute), []storage.SpotPoint{
		{CycleAt: t0.Add(30 * time.Minute), Spot: 25070},
	})
	require.True(t, changed)
	require.NotNil(t, row1.Outcome30m)
	assert.Equal(t, OutCorrect, *row1.Outcome30m)

	row2 := storage.AgentPrediction{
		CycleAt: t0.Add(30 * time.Minute), Agent: AgentVolatilityShadow, AgentVersion: VolatilityShadowVersion,
		Symbol: "NIFTY", Direction: VolPredSmaller, Spot: &s0,
		Details: map[string]any{"implied_move": 50.0, "prev_period_outcome": VolPredLarger},
	}
	// Move is -20 (<50) -> smaller -> row2 correct, always- hits, prev misses.
	changed = ScoreRow(&row2, t0.Add(65*time.Minute), []storage.SpotPoint{
		{CycleAt: t0.Add(60 * time.Minute), Spot: 24980},
	})
	require.True(t, changed)
	require.NotNil(t, row2.Outcome30m)
	assert.Equal(t, OutCorrect, *row2.Outcome30m)

	// Build() must exclude volatility_shadow from directional agent lines.
	assert.Empty(t, Build([]storage.AgentPrediction{row1, row2}))

	v := SummariseVolatility([]storage.AgentPrediction{row1, row2})
	assert.Equal(t, 2, v.N)
	assert.Equal(t, 2, v.Hits)
	assert.InDelta(t, 1.0, v.HitRate, 1e-9)
	assert.InDelta(t, 0.5, v.AlwaysLarger, 1e-9)
	assert.InDelta(t, 0.5, v.AlwaysSmaller, 1e-9)
	assert.InDelta(t, 0.5, v.SameAsPrev, 1e-9)
	assert.Equal(t, VerdictInsufficient, v.Verdict) // n=2 < 100
}
