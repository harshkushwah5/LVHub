package scorecard

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

func at(h, m int) time.Time { return time.Date(2026, 12, 21, h, m, 0, 0, ist) } // Monday
func fp(v float64) *float64 { return &v }
func sp(s string) *string   { return &s }

func TestOutcomeFlatBandsAndSigns(t *testing.T) {
	// 30 minutes: flat when |move| < 0.05%. 24,000 -> 24,011 is +0.0458%: flat.
	m, out := Outcome("bullish", 24000, 24011, Flat30mPct)
	assert.InDelta(t, 0.0458, m, 1e-4)
	assert.Equal(t, OutFlat, out)
	// 24,000 -> 24,013 is +0.0542%: decisive.
	_, out = Outcome("bullish", 24000, 24013, Flat30mPct)
	assert.Equal(t, OutCorrect, out)
	_, out = Outcome("bearish", 24000, 24013, Flat30mPct)
	assert.Equal(t, OutWrong, out)
	// The close band is wider: +0.0542% is flat at the close (< 0.10%), -0.125% is decisive.
	_, out = Outcome("bullish", 24000, 24013, FlatClosePct)
	assert.Equal(t, OutFlat, out)
	_, out = Outcome("bearish", 24000, 23970, FlatClosePct)
	assert.Equal(t, OutCorrect, out)
	// Neutral predictions get no outcome; a missing price is unscored.
	_, out = Outcome("neutral", 24000, 24500, Flat30mPct)
	assert.Equal(t, OutNeutral, out)
	_, out = Outcome("bullish", 0, 24500, Flat30mPct)
	assert.Equal(t, OutUnscored, out)
}

func TestPick30mWindow(t *testing.T) {
	c := at(10, 0)
	spots := []storage.SpotPoint{
		{CycleAt: at(10, 26), Spot: 1}, // 4 minutes early: outside
		{CycleAt: at(10, 28), Spot: 2}, // 2 minutes early
		{CycleAt: at(10, 31), Spot: 3}, // 1 minute late: closest
		{CycleAt: at(10, 34), Spot: 4}, // 4 minutes late: outside
	}
	p, ok := Pick30m(c, spots)
	require.True(t, ok)
	assert.Equal(t, 3.0, p.Spot)
	_, ok = Pick30m(c, []storage.SpotPoint{spots[0], spots[3]})
	assert.False(t, ok, "nothing within 3 minutes -> unscored, never a price from outside the window")
	// Exactly 3 minutes either way still counts; equal gaps take the earlier cycle.
	p, ok = Pick30m(c, []storage.SpotPoint{{CycleAt: at(10, 33), Spot: 9}, {CycleAt: at(10, 27), Spot: 8}})
	require.True(t, ok)
	assert.Equal(t, 8.0, p.Spot)
}

func TestPickCloseWindow(t *testing.T) {
	c := at(11, 0)
	p, ok := PickClose(c, []storage.SpotPoint{
		{CycleAt: at(15, 15), Spot: 1}, {CycleAt: at(15, 20), Spot: 2}, {CycleAt: at(15, 25), Spot: 3},
		{CycleAt: at(15, 30).Add(20 * time.Second), Spot: 4}, {CycleAt: at(15, 31), Spot: 5},
	})
	require.True(t, ok)
	assert.Equal(t, 4.0, p.Spot, "the last cycle between 15:20 and 15:30")
	_, ok = PickClose(c, []storage.SpotPoint{{CycleAt: at(15, 15), Spot: 1}, {CycleAt: at(15, 31), Spot: 5}})
	assert.False(t, ok)
	// A spot from the next day is never used.
	_, ok = PickClose(c, []storage.SpotPoint{{CycleAt: at(15, 25).AddDate(0, 0, 1), Spot: 1}})
	assert.False(t, ok)
}

func TestScoreRowHorizonsAndUnscoredPaths(t *testing.T) {
	spots := []storage.SpotPoint{{CycleAt: at(10, 30), Spot: 24030}, {CycleAt: at(15, 25), Spot: 23900}}
	p := storage.AgentPrediction{CycleAt: at(10, 0), Direction: "bullish", Spot: fp(24000)}

	// 10:32: the 30-minute window (to 10:33) is still open: nothing scored.
	assert.False(t, ScoreRow(&p, at(10, 32), spots))
	// 10:33: 30m scored (+0.125% -> correct), the close not yet.
	assert.True(t, ScoreRow(&p, at(10, 33), spots))
	assert.Equal(t, OutCorrect, *p.Outcome30m)
	assert.InDelta(t, 0.125, *p.Move30mPct, 1e-9)
	assert.Nil(t, p.OutcomeClose)
	assert.Nil(t, p.ScoredAt)
	// 15:35: close scored (-0.4167% -> wrong) and the row is done.
	assert.True(t, ScoreRow(&p, at(15, 35), spots))
	assert.Equal(t, OutWrong, *p.OutcomeClose)
	assert.Equal(t, 23900.0, *p.SpotClose)
	require.NotNil(t, p.ScoredAt)
	assert.False(t, ScoreRow(&p, at(16, 0), spots), "a finished row is not touched again")

	// No spot at the cycle -> both horizons unscored.
	q := storage.AgentPrediction{CycleAt: at(10, 0), Direction: "bearish"}
	ScoreRow(&q, at(15, 40), spots)
	assert.Equal(t, OutUnscored, *q.Outcome30m)
	assert.Equal(t, OutUnscored, *q.OutcomeClose)
	// Nothing in either window -> unscored.
	r := storage.AgentPrediction{CycleAt: at(11, 0), Direction: "bearish", Spot: fp(24000)}
	ScoreRow(&r, at(15, 40), []storage.SpotPoint{{CycleAt: at(11, 40), Spot: 23000}})
	assert.Equal(t, OutUnscored, *r.Outcome30m)
	assert.Equal(t, OutUnscored, *r.OutcomeClose)
	// Neutral rows get the later spot but no outcome.
	n := storage.AgentPrediction{CycleAt: at(10, 0), Direction: "neutral", Spot: fp(24000)}
	ScoreRow(&n, at(15, 40), spots)
	assert.Equal(t, OutNeutral, *n.Outcome30m)
}

func TestWilsonKnownValues(t *testing.T) {
	lo, hi := Wilson(50, 100)
	assert.InDelta(t, 0.4038, lo, 1e-4)
	assert.InDelta(t, 0.5962, hi, 1e-4)
	lo, hi = Wilson(8, 10)
	assert.InDelta(t, 0.4902, lo, 1e-4)
	assert.InDelta(t, 0.9433, hi, 1e-4)
	lo, hi = Wilson(0, 10)
	assert.InDelta(t, 0.0, lo, 1e-9)
	assert.InDelta(t, 0.2775, hi, 1e-4)
	lo, _ = Wilson(0, 0)
	assert.True(t, math.IsNaN(lo))
}

func row(cycle time.Time, dir string, conf float64, out string, move float64) storage.AgentPrediction {
	return storage.AgentPrediction{CycleAt: cycle, Agent: "a", AgentVersion: "v", Symbol: "NIFTY", Direction: dir,
		Confidence: fp(conf), Spot: fp(24000), Outcome30m: sp(out), Move30mPct: fp(move), OutcomeClose: sp(out), MoveClosePct: fp(move)}
}

func TestNonOverlapSampling(t *testing.T) {
	rows := []storage.AgentPrediction{
		row(at(9, 20), "bullish", 0.7, OutCorrect, 0.1), // before 09:30: not sampled at 30m, before 10:00: not at close
		row(at(9, 30), "neutral", 0.7, OutNeutral, 0.1), // neutral never sampled
		row(at(9, 35), "bullish", 0.7, OutCorrect, 0.1), // first non-neutral in 09:30-10:00
		row(at(9, 40), "bearish", 0.7, OutWrong, 0.1),   // same block: skipped
		row(at(10, 5), "bearish", 0.7, OutWrong, 0.1),   // 10:00 block; also the day's close sample
		row(at(14, 55), "bullish", 0.7, OutCorrect, 0.1),
		row(at(15, 0), "bullish", 0.7, OutCorrect, 0.1), // 15:00 and later: not sampled at 30m
	}
	s := Sample30m(rows)
	require.Len(t, s, 3)
	assert.Equal(t, at(9, 35), s[0].CycleAt)
	assert.Equal(t, at(10, 5), s[1].CycleAt)
	assert.Equal(t, at(14, 55), s[2].CycleAt)
	c := SampleClose(rows)
	require.Len(t, c, 1)
	assert.Equal(t, at(10, 5), c[0].CycleAt)
}

// manyDays makes one sampled 30m row per half-hour block (11 a day) over enough days for n rows.
func manyDays(n int, f func(i int) (dir string, out string, move float64, conf float64)) []storage.AgentPrediction {
	var rows []storage.AgentPrediction
	for i := 0; i < n; i++ {
		day, block := i/11, i%11
		cycle := at(9, 35).AddDate(0, 0, day).Add(time.Duration(block) * 30 * time.Minute)
		d, o, m, c := f(i)
		rows = append(rows, row(cycle, d, c, o, m))
	}
	return rows
}

func TestVerdictsAndBaseline(t *testing.T) {
	// 99 decisive rows: insufficient however good.
	l := Summarise(manyDays(99, func(int) (string, string, float64, float64) { return "bullish", OutCorrect, 0.2, 0.7 }), Horizon30m)
	assert.Equal(t, 99, l.N)
	assert.Equal(t, VerdictInsufficient, l.Verdict)

	// 200 rows, 70% correct, market up on half of them and the agent calls both sides:
	// always-bullish = always-bearish = 50%, Wilson(140, 200) lower bound 0.633 > 0.5 -> skill.
	skill := manyDays(200, func(i int) (string, string, float64, float64) {
		up := i%2 == 0
		correct := i%10 < 7
		dir := "bullish"
		if up != correct {
			dir = "bearish"
		}
		out := OutWrong
		if correct {
			out = OutCorrect
		}
		move := -0.2
		if up {
			move = 0.2
		}
		return dir, out, move, 0.5 + float64(i%3)/10
	})
	l = Summarise(skill, Horizon30m)
	assert.Equal(t, 200, l.N)
	assert.Equal(t, 140, l.Hits)
	assert.InDelta(t, 0.5, l.AlwaysBullish, 1e-9)
	assert.InDelta(t, 0.5, l.AlwaysBearish, 1e-9)
	assert.InDelta(t, 0.633, l.WilsonLow, 1e-3)
	assert.Equal(t, VerdictSkill, l.Verdict)
	require.Len(t, l.Calibration, 3)
	assert.Equal(t, 200, l.Calibration[0].N+l.Calibration[1].N+l.Calibration[2].N)

	// Same 70% hit rate, but the market rose on 80% of the rows and the agent is always bullish
	// except where it is wrong: always-bullish scores 80%, so 70% is no evidence of skill.
	trend := manyDays(200, func(i int) (string, string, float64, float64) {
		up := i%10 < 8
		correct := i%10 < 7 // the first 7 of every 10 are up days called bullish
		dir := "bullish"
		if !correct {
			if up {
				dir = "bearish"
			} else {
				dir = "bullish"
			}
		}
		out := OutWrong
		if correct {
			out = OutCorrect
		}
		move := -0.2
		if up {
			move = 0.2
		}
		return dir, out, move, 0.7
	})
	l = Summarise(trend, Horizon30m)
	assert.InDelta(t, 0.7, l.HitRate, 1e-9)
	assert.InDelta(t, 0.8, l.AlwaysBullish, 1e-9)
	assert.Equal(t, VerdictNoEvidence, l.Verdict)

	// Close horizon floor is 40: 40 rows over 40 days at 50% -> no evidence of skill.
	var closeRows []storage.AgentPrediction
	for d := 0; d < 40; d++ {
		out := OutCorrect
		if d%2 == 1 {
			out = OutWrong
		}
		closeRows = append(closeRows, row(at(10, 5).AddDate(0, 0, d), "bullish", 0.6, out, 0.3))
	}
	l = Summarise(closeRows, HorizonClose)
	assert.Equal(t, 40, l.N)
	assert.Equal(t, 40, l.Days)
	assert.Equal(t, VerdictNoEvidence, l.Verdict)

	// Flat, unscored and pending rows are counted apart and are not in n; coverage counts neutral rows.
	mixed := []storage.AgentPrediction{
		row(at(9, 35), "bullish", 0.6, OutFlat, 0.01),
		row(at(10, 5), "bullish", 0.6, OutUnscored, 0),
		row(at(10, 10), "neutral", 0.6, OutNeutral, 0),
	}
	pending := row(at(10, 35), "bearish", 0.6, OutCorrect, 0)
	pending.Outcome30m = nil
	mixed = append(mixed, pending)
	l = Summarise(mixed, Horizon30m)
	assert.Equal(t, 0, l.N)
	assert.Equal(t, 1, l.Flat)
	assert.Equal(t, 1, l.Unscored)
	assert.Equal(t, 1, l.Pending)
	assert.InDelta(t, 0.75, l.Coverage, 1e-9)
}

func TestBuildAndFormat(t *testing.T) {
	rows := []storage.AgentPrediction{row(at(9, 35), "bullish", 0.6, OutCorrect, 0.2)}
	other := row(at(9, 35), "bearish", 0.6, OutWrong, 0.2)
	other.Agent = "b"
	lines := Build(append(rows, other))
	require.Len(t, lines, 4) // two agents x two horizons
	assert.Equal(t, "a", lines[0].Agent)
	assert.Equal(t, Horizon30m, lines[0].Horizon)
	text := FormatTable(lines, 30)
	assert.Contains(t, text, "insufficient sample")
	assert.Len(t, DailyLines(lines), 2)
}

type failingStore struct{}

func (failingStore) InsertAgentPredictions(context.Context, []storage.AgentPrediction) (int, error) {
	return 0, errors.New("db down")
}
func (failingStore) UnscoredAgentPredictions(context.Context, time.Time) ([]storage.AgentPrediction, error) {
	panic("boom")
}
func (failingStore) CycleSpots(context.Context, string, time.Time, time.Time) ([]storage.SpotPoint, error) {
	return nil, errors.New("db down")
}
func (failingStore) UpdateAgentPredictionScore(context.Context, storage.AgentPrediction) error {
	return errors.New("db down")
}
func (failingStore) AgentPredictionsSince(context.Context, time.Time) ([]storage.AgentPrediction, error) {
	return nil, errors.New("db down")
}

func TestLedgerFailuresNeverEscape(t *testing.T) {
	l := NewLedger(failingStore{})
	assert.NotPanics(t, func() {
		l.Record(context.Background(), []storage.AgentPrediction{{Agent: "a"}})
		assert.Equal(t, 0, l.ScoreMatured(context.Background(), at(15, 40)))
	})
	var nilLedger *Ledger
	assert.NotPanics(t, func() { nilLedger.Record(context.Background(), nil) })
}
