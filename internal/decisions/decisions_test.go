package decisions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/manager"
	"github.com/harshkushwah5/LVHub/internal/scorecard"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// seeded is a test store holding the facts directly.
type seeded struct {
	cycles, scoreRows, optionDays map[string]int
	events                        []storage.OpsEvent
	outbound                      []storage.OutboundFact
	preds                         []storage.AgentPrediction
	cyclesErr                     error
}

func (s *seeded) CompletedCyclesPerDay(context.Context, time.Time) (map[string]int, error) {
	return s.cycles, s.cyclesErr
}
func (s *seeded) ScorecardRowsPerDay(context.Context, time.Time) (map[string]int, error) {
	return s.scoreRows, nil
}
func (s *seeded) ScorecardSessionsPerDay(context.Context) (map[string]int, error) {
	return s.scoreRows, nil
}
func (s *seeded) OptionHistoryPerDay(context.Context) (map[string]int, error) {
	return s.optionDays, nil
}
func (s *seeded) OpsEvents(context.Context) ([]storage.OpsEvent, error) { return s.events, nil }
func (s *seeded) OutboundFacts(context.Context, time.Time) ([]storage.OutboundFact, error) {
	return s.outbound, nil
}
func (s *seeded) AgentPredictionsSince(context.Context, time.Time) ([]storage.AgentPrediction, error) {
	return s.preds, nil
}

func at(day string, h, m int) time.Time {
	d, _ := time.ParseInLocation("2006-01-02", day, ist)
	return d.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
}

// tradingDays returns n weekdays starting Monday 2026-12-21.
func tradingDays(n int) []string {
	var out []string
	d := time.Date(2026, 12, 21, 0, 0, 0, 0, ist)
	for len(out) < n {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			out = append(out, d.Format("2006-01-02"))
		}
		d = d.AddDate(0, 0, 1)
	}
	return out
}

var recording = storage.OpsEvent{At: at("2026-12-20", 3, 40), Kind: storage.OpsKindRecording, Event: storage.OpsEventStart}

func start(day string, enabled, dry bool) storage.OpsEvent {
	return storage.OpsEvent{At: at(day, 9, 0), Kind: storage.OpsKindStart, Event: storage.OpsEventStart,
		Details: map[string]any{"bridge_enabled": enabled, "bridge_dry_run": dry}}
}

func rowOf(t *testing.T, rows []Row, name string) Row {
	for _, r := range rows {
		if r.Decision == name {
			return r
		}
	}
	t.Fatalf("no row %q", name)
	return Row{}
}

func eval(t *testing.T, s *seeded, approval string, now time.Time) []Row {
	dir := t.TempDir()
	p := filepath.Join(dir, "approvals.md")
	if approval != "" {
		require.NoError(t, os.WriteFile(p, []byte("# approvals\n"+approval+"\n"), 0o644))
	}
	return Evaluate(Gather(context.Background(), s, p, now), now)
}

func later(days []string) time.Time { return at(days[len(days)-1], 20, 0) }

func TestBridgeDryRunThreeStatesAnd59CyclesIsNotFull(t *testing.T) {
	d := tradingDays(1)
	s := &seeded{cycles: map[string]int{d[0]: 59}, events: []storage.OpsEvent{recording}}
	r := rowOf(t, eval(t, s, "bridge-dry-run: approved 2026-12-22", later(d)), "Bridge dry-run")
	assert.Equal(t, NotMet, r.Status, "59 cycles is not a full session")
	assert.Contains(t, r.Numbers[0], "full sessions: 0 of 1")

	s.cycles[d[0]] = 60
	r = rowOf(t, eval(t, s, "", later(d)), "Bridge dry-run")
	assert.Equal(t, NotMet, r.Status, "a full session without Harsh's approval line")
	r = rowOf(t, eval(t, s, "bridge-dry-run: approved 2026-12-22", later(d)), "Bridge dry-run")
	assert.Equal(t, Met, r.Status)

	// A session from before the scorecard spec does not count.
	s.cycles = map[string]int{"2026-12-18": 75}
	r = rowOf(t, eval(t, s, "bridge-dry-run: approved 2026-12-22", time.Date(2026, 12, 20, 20, 0, 0, 0, ist)), "Bridge dry-run")
	assert.Equal(t, NotMet, r.Status)

	s.cyclesErr = errors.New("db down")
	r = rowOf(t, eval(t, s, "bridge-dry-run: approved 2026-12-22", later(d)), "Bridge dry-run")
	assert.Equal(t, CannotTell, r.Status)
	assert.NotEmpty(t, r.Missing)
}

func TestTodayInProgressIsNotASession(t *testing.T) {
	d := tradingDays(1)
	s := &seeded{cycles: map[string]int{d[0]: 70}, events: []storage.OpsEvent{recording}}
	r := rowOf(t, eval(t, s, "bridge-dry-run: approved 2026-12-22", at(d[0], 14, 0)), "Bridge dry-run")
	assert.Equal(t, NotMet, r.Status)
}

func TestBridgeLiveShadowThreeStates(t *testing.T) {
	days := tradingDays(5)
	s := &seeded{cycles: map[string]int{}, events: []storage.OpsEvent{recording}}
	for _, d := range days {
		s.cycles[d] = 70
		s.events = append(s.events, start(d, true, true))
	}
	assert.Equal(t, Met, rowOf(t, eval(t, s, "", later(days)), "Bridge live shadow").Status)

	// A stall on one day: 4 clean, NOT MET.
	s.events = append(s.events, storage.OpsEvent{At: at(days[2], 11, 0), Kind: storage.OpsKindStall, Event: storage.OpsEventOpen})
	assert.Equal(t, NotMet, rowOf(t, eval(t, s, "", later(days)), "Bridge live shadow").Status)

	// Recording began after the sessions opened: nothing can be judged -> CANNOT TELL.
	late := &seeded{cycles: s.cycles, events: []storage.OpsEvent{{At: at(days[4], 12, 0), Kind: storage.OpsKindRecording, Event: storage.OpsEventStart}}}
	r := rowOf(t, eval(t, late, "", later(days)), "Bridge live shadow")
	assert.Equal(t, CannotTell, r.Status)
	assert.NotEmpty(t, r.Missing)

	// An outbound error spoils a session; a session in live mode is not a dry-run session.
	s2 := &seeded{cycles: s.cycles, events: []storage.OpsEvent{recording}}
	for i, d := range days {
		s2.events = append(s2.events, start(d, true, i != 0))
	}
	assert.Equal(t, NotMet, rowOf(t, eval(t, s2, "", later(days)), "Bridge live shadow").Status)
}

func TestRetirePaperTraderThreeStatesAndUnansweredSignalBlocks(t *testing.T) {
	days := tradingDays(10)
	s := &seeded{cycles: map[string]int{}, events: []storage.OpsEvent{recording}}
	for i, d := range days {
		s.cycles[d] = 70
		s.events = append(s.events, start(d, true, false))
		s.outbound = append(s.outbound, storage.OutboundFact{LVHubSignalID: i + 1, SentAt: at(d, 10, 0), Status: "executed", FillOrReject: true})
	}
	assert.Equal(t, Met, rowOf(t, eval(t, s, "", later(days)), "Retire LVHub's paper trader").Status)

	// One signal with no callback blocks its session.
	s.outbound = append(s.outbound, storage.OutboundFact{LVHubSignalID: 99, SentAt: at(days[3], 11, 0), Status: "acked"})
	r := rowOf(t, eval(t, s, "", later(days)), "Retire LVHub's paper trader")
	assert.Equal(t, NotMet, r.Status)
	assert.Contains(t, strings.Join(r.Numbers, "|"), "unanswered signal: 1")

	// Bridge mode not recorded for the sessions (recording began after them) -> CANNOT TELL.
	s.outbound = s.outbound[:10]
	late := &seeded{cycles: s.cycles, outbound: s.outbound,
		events: []storage.OpsEvent{{At: later(days), Kind: storage.OpsKindRecording, Event: storage.OpsEventStart}}}
	assert.Equal(t, CannotTell, rowOf(t, eval(t, late, "", later(days)), "Retire LVHub's paper trader").Status)
}

func preds(agent, version string, hits, n int) []storage.AgentPrediction {
	var out []storage.AgentPrediction
	for i := 0; i < n; i++ {
		day, block := i/11, i%11
		c := at("2026-12-21", 9, 35).AddDate(0, 0, day).Add(time.Duration(block) * 30 * time.Minute)
		dir, move, oc := "bullish", 0.2, scorecard.OutCorrect
		if i%2 == 1 { // market down half the time: always-one-side baselines are 50%
			dir, move = "bearish", -0.2
		}
		if i >= hits {
			oc = scorecard.OutWrong
			if dir == "bullish" {
				dir = "bearish"
			} else {
				dir = "bullish"
			}
		}
		sp, mv, conf := 24000.0, move, 0.6
		out = append(out, storage.AgentPrediction{CycleAt: c, Agent: agent, AgentVersion: version, Symbol: "NIFTY",
			Direction: dir, Confidence: &conf, Spot: &sp, Outcome30m: &oc, Move30mPct: &mv})
	}
	return out
}

func TestScoredModeThreeStatesAndOldVersionDoesNotCount(t *testing.T) {
	now := time.Date(2027, 2, 1, 20, 0, 0, 0, ist)
	s := &seeded{events: []storage.OpsEvent{recording}}
	// 180 of 200 right: Wilson lower bound ~0.85 -> skill.
	s.preds = append(preds("market_trend", CurrentVersions["market_trend"], 180, 200),
		preds("news_sentiment", "2026-01-01", 180, 200)...) // skill, but on an old version
	r := rowOf(t, eval(t, s, "", now), "consensus.mode: scored")
	assert.Equal(t, NotMet, r.Status, "one skill agent on its current version is not enough")
	joined := strings.Join(r.Numbers, "|")
	assert.Contains(t, joined, "market_trend (2026-12-20): skill, n=200")
	assert.Contains(t, joined, "news_sentiment (2026-12-20): no scorecard rows yet, n=0")

	s.preds = append(s.preds, preds("mtf", CurrentVersions["mtf"], 180, 200)...)
	assert.Equal(t, Met, rowOf(t, eval(t, s, "", now), "consensus.mode: scored").Status)

	bad := &errPreds{seeded: s}
	f := Gather(context.Background(), bad, filepath.Join(t.TempDir(), "none.md"), now)
	assert.Equal(t, CannotTell, rowOf(t, Evaluate(f, now), "consensus.mode: scored").Status)
}

type errPreds struct{ seeded *seeded }

func (e *errPreds) CompletedCyclesPerDay(c context.Context, t time.Time) (map[string]int, error) {
	return e.seeded.CompletedCyclesPerDay(c, t)
}
func (e *errPreds) ScorecardRowsPerDay(c context.Context, t time.Time) (map[string]int, error) {
	return e.seeded.ScorecardRowsPerDay(c, t)
}
func (e *errPreds) ScorecardSessionsPerDay(c context.Context) (map[string]int, error) {
	return e.seeded.ScorecardSessionsPerDay(c)
}
func (e *errPreds) OptionHistoryPerDay(c context.Context) (map[string]int, error) {
	return e.seeded.OptionHistoryPerDay(c)
}
func (e *errPreds) OpsEvents(c context.Context) ([]storage.OpsEvent, error) {
	return e.seeded.OpsEvents(c)
}
func (e *errPreds) OutboundFacts(c context.Context, t time.Time) ([]storage.OutboundFact, error) {
	return e.seeded.OutboundFacts(c, t)
}
func (e *errPreds) AgentPredictionsSince(context.Context, time.Time) ([]storage.AgentPrediction, error) {
	return nil, errors.New("db down")
}

func TestScheduledGenerationThreeStates(t *testing.T) {
	days := tradingDays(10)
	s := &seeded{cycles: map[string]int{}, scoreRows: map[string]int{}, events: []storage.OpsEvent{recording}}
	for _, d := range days {
		s.cycles[d], s.scoreRows[d] = 70, 400
	}
	assert.Equal(t, Met, rowOf(t, eval(t, s, "", later(days)), "Scheduled generation back on").Status)

	s.scoreRows[days[5]] = 0 // no scorecard rows that day
	assert.Equal(t, NotMet, rowOf(t, eval(t, s, "", later(days)), "Scheduled generation back on").Status)

	s.scoreRows[days[5]] = 400
	late := &seeded{cycles: s.cycles, scoreRows: s.scoreRows,
		events: []storage.OpsEvent{{At: at(days[9], 23, 0), Kind: storage.OpsKindRecording, Event: storage.OpsEventStart}}}
	r := rowOf(t, eval(t, late, "", later(days)), "Scheduled generation back on")
	assert.Equal(t, CannotTell, r.Status)
	assert.Contains(t, r.Missing[0], "stall incidents not recorded")
}

func TestVolatilityCountsThreeStates(t *testing.T) {
	now := time.Date(2027, 3, 1, 20, 0, 0, 0, ist)
	s := &seeded{scoreRows: map[string]int{}, optionDays: map[string]int{}, events: []storage.OpsEvent{recording}}
	for i, d := range tradingDays(20) {
		s.scoreRows[d] = 10
		if i < 15 {
			s.optionDays[d] = 500
		}
	}
	assert.Equal(t, Met, rowOf(t, eval(t, s, "", now), "Volatility agent (future)").Status)
	delete(s.optionDays, tradingDays(1)[0])
	assert.Equal(t, NotMet, rowOf(t, eval(t, s, "", now), "Volatility agent (future)").Status)
	f := Gather(context.Background(), s, "", now)
	f.OptionDaysErr = errors.New("db down")
	assert.Equal(t, CannotTell, rowOf(t, Evaluate(f, now), "Volatility agent (future)").Status)
}

func TestOutputTextAndJSON(t *testing.T) {
	s := &seeded{events: []storage.OpsEvent{recording}}
	var buf bytes.Buffer
	rows, err := Run(context.Background(), s, filepath.Join(t.TempDir(), "approvals.md"), &buf, false, time.Date(2026, 12, 20, 8, 0, 0, 0, ist))
	require.NoError(t, err)
	assert.Len(t, rows, 6)
	assert.Contains(t, buf.String(), "0 of 6 MET")
	assert.Equal(t, "Pending decisions: 0 of 6 preconditions MET (lvhub decisions-status for details).", DailyLine(rows))

	buf.Reset()
	_, err = Run(context.Background(), s, "", &buf, true, time.Date(2026, 12, 20, 8, 0, 0, 0, ist))
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &out))
	assert.EqualValues(t, 0, out["met"])
}

func TestCurrentVersionsMatchTheScoredConsensus(t *testing.T) {
	assert.Equal(t, manager.ScoredAgents, CurrentVersions)
}

// The command opens no listener: the package it runs cannot reach the HTTP server, the agent
// runner or the Telegram bot, and the subcommand returns before any of them start.
func TestCommandOpensNoListener(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/harshkushwah5/LVHub/internal/decisions").Output()
	if err != nil {
		t.Skipf("go list unavailable: %v", err)
	}
	deps := string(out)
	for _, banned := range []string{"github.com/gofiber/fiber", "LVHub/internal/api", "LVHub/internal/manager", "LVHub/internal/bot", "LVHub/internal/bridge"} {
		assert.NotContains(t, deps, banned, fmt.Sprintf("decisions must not depend on %s", banned))
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "cmd", "lvhub", "main.go"))
	require.NoError(t, err)
	main := string(src)
	// The listener is opened only inside serve (serve.go); main reaches serve last.
	serveSrc, err := os.ReadFile(filepath.Join("..", "..", "cmd", "lvhub", "serve.go"))
	require.NoError(t, err)
	assert.Contains(t, string(serveSrc), ".Listen(")
	assert.NotContains(t, main, ".Listen(")
	cmd := strings.Index(main, `if subcmd == "decisions-status" {`)
	listen := strings.Index(main, "serve(ctx")
	require.True(t, cmd > 0 && listen > 0)
	assert.Less(t, cmd, listen, "decisions-status returns before the server listens")
	assert.Contains(t, main[cmd:cmd+400], "return")
}
