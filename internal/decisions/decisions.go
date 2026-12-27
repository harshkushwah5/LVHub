// Package decisions answers, from stored data only, whether each pending decision in
// docs/DECISIONS.md has its precondition met. It reads; it never writes, never starts the server,
// the agents or the price feed, and never guesses: when the data cannot answer, the status is
// CANNOT TELL with what is missing.
package decisions

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/scorecard"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/harshkushwah5/LVHub/internal/timeframe"
)

// Statuses.
const (
	Met        = "MET"
	NotMet     = "NOT MET"
	CannotTell = "CANNOT TELL"
	Shadow     = "SHADOW" // measurement only; never counted as a decision precondition
)

// Thresholds from the 2026-12-20b spec and docs/DECISIONS.md.
const (
	FullSessionCycles      = 60
	DryRunSessionsNeeded   = 5
	LiveShadowNeeded       = 10
	SkillAgentsNeeded      = 2
	BaseLoopSessionsNeeded = 10
	VolScorecardSessions   = 20
	VolOptionSessions      = 15
	DefaultApprovalsPath   = "docs/approvals.md"
)

var ist = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Kolkata"); err == nil && loc != nil {
		return loc
	}
	return time.FixedZone("IST", 5*3600+30*60)
}()

// Since is when the scorecard-and-safety spec went in (head 73ea250, 2026-12-20 IST): sessions
// before it do not count towards any decision.
var Since = time.Date(2026, 12, 20, 0, 0, 0, 0, ist)

// CurrentVersions are the scored agents and their current logic version.
var CurrentVersions = map[string]string{
	"market_trend":   agents.MarketTrendVersion,
	"news_sentiment": agents.NewsSentimentVersion,
	"options_chain":  agents.OptionsChainVersion,
	"mtf":            timeframe.MTFVersion,
}

// Source is the stored data the status reads.
type Source interface {
	CompletedCyclesPerDay(ctx context.Context, since time.Time) (map[string]int, error)
	ScorecardRowsPerDay(ctx context.Context, since time.Time) (map[string]int, error)
	ScorecardSessionsPerDay(ctx context.Context) (map[string]int, error)
	OptionHistoryPerDay(ctx context.Context) (map[string]int, error)
	OpsEvents(ctx context.Context) ([]storage.OpsEvent, error)
	OutboundFacts(ctx context.Context, since time.Time) ([]storage.OutboundFact, error)
	AgentPredictionsSince(ctx context.Context, since time.Time) ([]storage.AgentPrediction, error)
}

// ShadowSource is an optional extension of Source providing session day-type metadata.
type ShadowSource interface {
	SessionDayTypes(ctx context.Context) ([]storage.SessionDayType, error)
}

// Facts is everything read, with the error of each read.
type Facts struct {
	Cycles           map[string]int
	CyclesErr        error
	ScoreRows        map[string]int
	ScoreRowsErr     error
	ScoreSessions    map[string]int
	ScoreSessionsErr error
	OptionDays       map[string]int
	OptionDaysErr    error
	Events           []storage.OpsEvent
	EventsErr        error
	Outbound         []storage.OutboundFact
	OutboundErr      error
	Lines            []scorecard.Line
	LinesErr         error
	VolShadow        scorecard.VolatilityLine
	DayTypeSummary   []scorecard.DayTypeSummary
	DayTypesErr      error
	Approval         string
	ApprovalErr      error
}

// Gather reads every fact. Each failure is kept with its fact, never fatal.
func Gather(ctx context.Context, src Source, approvalsPath string, now time.Time) Facts {
	var f Facts
	f.Cycles, f.CyclesErr = src.CompletedCyclesPerDay(ctx, Since)
	f.ScoreRows, f.ScoreRowsErr = src.ScorecardRowsPerDay(ctx, Since)
	f.ScoreSessions, f.ScoreSessionsErr = src.ScorecardSessionsPerDay(ctx)
	f.OptionDays, f.OptionDaysErr = src.OptionHistoryPerDay(ctx)
	f.Events, f.EventsErr = src.OpsEvents(ctx)
	f.Outbound, f.OutboundErr = src.OutboundFacts(ctx, Since)
	var preds []storage.AgentPrediction
	if rows, err := src.AgentPredictionsSince(ctx, time.Time{}); err != nil {
		f.LinesErr = err
	} else {
		preds = rows
		f.Lines = scorecard.Build(preds)
		f.VolShadow = scorecard.SummariseVolatility(preds)
	}
	var dayTypes []storage.SessionDayType
	if ss, ok := src.(ShadowSource); ok {
		dt, err := ss.SessionDayTypes(ctx)
		if err != nil {
			f.DayTypesErr = err
		} else {
			dayTypes = dt
		}
	}
	f.DayTypeSummary = scorecard.BreakdownByDayType(preds, dayTypes)
	f.Approval, f.ApprovalErr = ReadApproval(approvalsPath)
	return f
}

var approvalRe = regexp.MustCompile(`^\s*bridge-dry-run:\s*approved\s+(\d{4}-\d{2}-\d{2})\b`)

// ReadApproval returns the "bridge-dry-run: approved <date>" line of docs/approvals.md, or "" when
// the file or the line is absent. The command never writes this file.
func ReadApproval(path string) (string, error) {
	fh, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer fh.Close() // opened for reading: nothing to recover from Close
	sc := bufio.NewScanner(fh)
	for sc.Scan() {
		if approvalRe.MatchString(sc.Text()) {
			return strings.TrimSpace(sc.Text()), nil
		}
	}
	return "", sc.Err()
}

// Row is one decision's answer.
type Row struct {
	Decision  string   `json:"decision"`
	Condition string   `json:"condition"`
	Numbers   []string `json:"numbers"`
	Status    string   `json:"status"`
	Missing   []string `json:"missing,omitempty"`
}

// mode is the bridge mode at some moment.
type mode struct {
	known, enabled, dryRun bool
}

func boolDetail(d map[string]any, k string) (bool, bool) {
	v, ok := d[k].(bool)
	return v, ok
}

// Session is what is known about one IST trading day.
type Session struct {
	Day         string `json:"day"`
	Cycles      int    `json:"cycles"`
	Full        bool   `json:"full"`
	ScoreRows   int    `json:"scorecard_rows"`
	StallKnown  bool   `json:"stall_known"`
	Stalled     bool   `json:"stalled"`
	ModeKnown   bool   `json:"bridge_mode_known"`
	AllDryRun   bool   `json:"all_dry_run"`
	AllLive     bool   `json:"all_live_shadow"`
	Signals     int    `json:"signals"`
	Answered    int    `json:"answered"`
	OutboundErr int    `json:"outbound_errors"`
}

func dayBounds(day string) (time.Time, time.Time, time.Time) {
	d, _ := time.ParseInLocation("2006-01-02", day, ist) // day is formatted by this package as 2006-01-02
	return d, d.Add(9 * time.Hour), d.Add(15*time.Hour + 45*time.Minute)
}

// modesDuring returns every bridge mode in effect between 09:00 and 15:45 IST on day: the last
// recorded mode before 09:00, then each change or start in the window. Unknown when nothing was
// recorded at or before the window, or when recording began after the window opened.
func modesDuring(day string, events []storage.OpsEvent) ([]mode, bool) {
	_, open, close := dayBounds(day)
	var recordingAt time.Time
	var before *mode
	var in []mode
	for _, e := range events {
		if e.Kind == storage.OpsKindRecording && recordingAt.IsZero() {
			recordingAt = e.At
		}
		if e.Kind != storage.OpsKindStart && e.Kind != storage.OpsKindBridgeMode {
			continue
		}
		en, ok1 := boolDetail(e.Details, "bridge_enabled")
		dry, ok2 := boolDetail(e.Details, "bridge_dry_run")
		m := mode{known: ok1 && ok2, enabled: en, dryRun: dry}
		switch {
		case e.At.Before(open):
			mm := m
			before = &mm
		case !e.At.After(close):
			in = append(in, m)
		}
	}
	if recordingAt.IsZero() || recordingAt.After(open) {
		return nil, false
	}
	var out []mode
	if before != nil {
		out = append(out, *before)
	}
	out = append(out, in...)
	if len(out) == 0 {
		return nil, false
	}
	for _, m := range out {
		if !m.known {
			return nil, false
		}
	}
	return out, true
}

// stallDuring reports whether a stall incident opened on day, and whether that can be known
// (ops_events recording had begun before the day's session opened).
func stallDuring(day string, events []storage.OpsEvent) (stalled, known bool) {
	_, open, _ := dayBounds(day)
	for _, e := range events {
		if e.Kind == storage.OpsKindRecording {
			if !e.At.After(open) {
				known = true
			}
			break
		}
	}
	for _, e := range events {
		if e.Kind == storage.OpsKindStall && e.Event == storage.OpsEventOpen && e.At.In(ist).Format("2006-01-02") == day {
			stalled = true
		}
	}
	return stalled, known
}

// Sessions builds the per-day picture for every day since Since with at least one completed
// cycle. A session still in progress (today before 15:45 IST) is left out.
func Sessions(f Facts, now time.Time) []Session {
	today := now.In(ist).Format("2006-01-02")
	_, _, todayClose := dayBounds(today)
	var days []string
	for d, n := range f.Cycles {
		if n <= 0 || d < Since.Format("2006-01-02") {
			continue
		}
		if d > today || (d == today && now.Before(todayClose)) {
			continue
		}
		days = append(days, d)
	}
	sort.Strings(days)
	out := make([]Session, 0, len(days))
	for _, d := range days {
		s := Session{Day: d, Cycles: f.Cycles[d], ScoreRows: f.ScoreRows[d]}
		s.Full = s.Cycles >= FullSessionCycles
		s.Stalled, s.StallKnown = stallDuring(d, f.Events)
		if modes, ok := modesDuring(d, f.Events); ok {
			s.ModeKnown = true
			s.AllDryRun, s.AllLive = true, true
			for _, m := range modes {
				s.AllDryRun = s.AllDryRun && m.enabled && m.dryRun
				s.AllLive = s.AllLive && m.enabled && !m.dryRun
			}
		}
		for _, o := range f.Outbound {
			if o.SentAt.In(ist).Format("2006-01-02") != d {
				continue
			}
			s.Signals++
			if o.FillOrReject {
				s.Answered++
			}
			if o.Status == "timeout" || o.Status == "error" || o.Status == "failed" {
				s.OutboundErr++
			}
		}
		out = append(out, s)
	}
	return out
}

// tally turns (qualifying, unknown, needed) into a status: MET when enough qualify, CANNOT TELL
// when the unknown sessions could still make up the difference, else NOT MET.
func tally(ok, unknown, need int) string {
	switch {
	case ok >= need:
		return Met
	case ok+unknown >= need:
		return CannotTell
	}
	return NotMet
}

// Evaluate answers every decision from the facts.
func Evaluate(f Facts, now time.Time) []Row {
	var rows []Row
	readErr := func(what string, err error) string { return fmt.Sprintf("%s could not be read: %v", what, err) }
	sessions := Sessions(f, now)

	// 1. Bridge dry-run.
	{
		r := Row{Decision: "Bridge dry-run",
			Condition: fmt.Sprintf("at least one full session (>= %d completed cycles) since %s, and docs/approvals.md has \"bridge-dry-run: approved <date>\" written by Harsh",
				FullSessionCycles, Since.Format("2006-01-02"))}
		full := 0
		for _, s := range sessions {
			if s.Full {
				full++
			}
		}
		approval := "none"
		if f.Approval != "" {
			approval = f.Approval
		}
		r.Numbers = []string{fmt.Sprintf("full sessions: %d of %d sessions", full, len(sessions)), "approval line: " + approval}
		switch {
		case f.CyclesErr != nil:
			r.Status, r.Missing = CannotTell, []string{readErr("completed cycles (research_manager consensus reports)", f.CyclesErr)}
		case f.ApprovalErr != nil:
			r.Status, r.Missing = CannotTell, []string{readErr(DefaultApprovalsPath, f.ApprovalErr)}
		case full >= 1 && f.Approval != "":
			r.Status = Met
		default:
			r.Status = NotMet
		}
		rows = append(rows, r)
	}

	// 2. Bridge live shadow.
	{
		r := Row{Decision: "Bridge live shadow",
			Condition: fmt.Sprintf("%d clean dry-run sessions (bridge enabled in dry run all session, >= %d cycles, no stall incident, no outbound error)",
				DryRunSessionsNeeded, FullSessionCycles)}
		clean, unknown := 0, 0
		var why []string
		for _, s := range sessions {
			if !s.Full || s.OutboundErr > 0 {
				continue
			}
			if s.ModeKnown && !s.AllDryRun {
				continue
			}
			if s.StallKnown && s.Stalled {
				continue
			}
			if !s.ModeKnown || !s.StallKnown {
				unknown++
				if !s.ModeKnown {
					why = append(why, s.Day+": bridge mode not recorded")
				}
				if !s.StallKnown {
					why = append(why, s.Day+": stall incidents not recorded")
				}
				continue
			}
			clean++
		}
		r.Numbers = []string{fmt.Sprintf("clean dry-run sessions: %d of %d needed", clean, DryRunSessionsNeeded),
			fmt.Sprintf("sessions that cannot be judged: %d", unknown)}
		r.Status = tally(clean, unknown, DryRunSessionsNeeded)
		switch {
		case f.CyclesErr != nil || f.EventsErr != nil || f.OutboundErr != nil:
			r.Status = CannotTell
			for _, e := range []struct {
				n string
				e error
			}{{"completed cycles", f.CyclesErr}, {"ops_events", f.EventsErr}, {"lvtrade_outbound", f.OutboundErr}} {
				if e.e != nil {
					r.Missing = append(r.Missing, readErr(e.n, e.e))
				}
			}
		case r.Status == CannotTell:
			r.Missing = why
		}
		rows = append(rows, r)
	}

	// 3. Retire LVHub's paper trader.
	{
		r := Row{Decision: "Retire LVHub's paper trader",
			Condition: fmt.Sprintf("%d live-shadow sessions in which every signal sent to LVTrade has a fill or a reject callback", LiveShadowNeeded)}
		ok, unknown, empty, blocked := 0, 0, 0, 0
		var why []string
		for _, s := range sessions {
			if !s.ModeKnown {
				if s.Signals > 0 && s.Answered == s.Signals {
					unknown++
					why = append(why, s.Day+": bridge mode not recorded")
				}
				continue
			}
			if !s.AllLive {
				continue
			}
			switch {
			case s.Signals == 0:
				empty++ // a session with nothing sent proves nothing and does not count
			case s.Answered < s.Signals:
				blocked++
			default:
				ok++
			}
		}
		r.Numbers = []string{fmt.Sprintf("qualifying live-shadow sessions: %d of %d needed", ok, LiveShadowNeeded),
			fmt.Sprintf("live-shadow sessions with an unanswered signal: %d", blocked),
			fmt.Sprintf("live-shadow sessions with no signal sent (not counted): %d", empty)}
		r.Status = tally(ok, unknown, LiveShadowNeeded)
		switch {
		case f.CyclesErr != nil || f.EventsErr != nil || f.OutboundErr != nil:
			r.Status = CannotTell
			r.Missing = []string{"completed cycles, ops_events or lvtrade_outbound could not be read"}
		case r.Status == CannotTell:
			r.Missing = why
		}
		rows = append(rows, r)
	}

	// 4. consensus.mode: scored.
	{
		r := Row{Decision: "consensus.mode: scored",
			Condition: fmt.Sprintf("at least %d agents have the scorecard verdict \"skill\" for their current agent_version on the 30-minute NIFTY horizon", SkillAgentsNeeded)}
		names := make([]string, 0, len(CurrentVersions))
		for a := range CurrentVersions {
			names = append(names, a)
		}
		sort.Strings(names)
		skill := 0
		for _, a := range names {
			found := false
			for _, l := range f.Lines {
				if l.Agent == a && l.AgentVersion == CurrentVersions[a] && l.Symbol == "NIFTY" && l.Horizon == scorecard.Horizon30m {
					found = true
					r.Numbers = append(r.Numbers, fmt.Sprintf("%s (%s): %s, n=%d", a, l.AgentVersion, l.Verdict, l.N))
					if l.Verdict == scorecard.VerdictSkill {
						skill++
					}
				}
			}
			if !found {
				r.Numbers = append(r.Numbers, fmt.Sprintf("%s (%s): no scorecard rows yet, n=0", a, CurrentVersions[a]))
			}
		}
		r.Numbers = append(r.Numbers, fmt.Sprintf("agents with skill: %d of %d needed", skill, SkillAgentsNeeded))
		switch {
		case f.LinesErr != nil:
			r.Status, r.Missing = CannotTell, []string{readErr("agent scorecard", f.LinesErr)}
		case skill >= SkillAgentsNeeded:
			r.Status = Met
		default:
			r.Status = NotMet
		}
		rows = append(rows, r)
	}

	// 5. Scheduled generation back on.
	{
		r := Row{Decision: "Scheduled generation back on",
			Condition: fmt.Sprintf("%d clean sessions of the base loop (>= %d cycles, scorecard rows written, no stall incident)", BaseLoopSessionsNeeded, FullSessionCycles)}
		clean, unknown := 0, 0
		var why []string
		for _, s := range sessions {
			if !s.Full || s.ScoreRows == 0 || (s.StallKnown && s.Stalled) {
				continue
			}
			if !s.StallKnown {
				unknown++
				why = append(why, s.Day+": stall incidents not recorded")
				continue
			}
			clean++
		}
		r.Numbers = []string{fmt.Sprintf("clean base-loop sessions: %d of %d needed", clean, BaseLoopSessionsNeeded),
			fmt.Sprintf("sessions that cannot be judged: %d", unknown)}
		r.Status = tally(clean, unknown, BaseLoopSessionsNeeded)
		switch {
		case f.CyclesErr != nil || f.ScoreRowsErr != nil || f.EventsErr != nil:
			r.Status = CannotTell
			r.Missing = []string{"completed cycles, agent_predictions or ops_events could not be read"}
		case r.Status == CannotTell:
			r.Missing = why
		}
		rows = append(rows, r)
	}

	// 6. Volatility agent (future): counts only.
	{
		r := Row{Decision: "Volatility agent (future)",
			Condition: fmt.Sprintf("scorecard has %d sessions; option chain history has %d sessions", VolScorecardSessions, VolOptionSessions)}
		sc, oc := len(f.ScoreSessions), len(f.OptionDays)
		r.Numbers = []string{fmt.Sprintf("scorecard sessions: %d of %d", sc, VolScorecardSessions),
			fmt.Sprintf("option chain history sessions: %d of %d", oc, VolOptionSessions)}
		switch {
		case f.ScoreSessionsErr != nil || f.OptionDaysErr != nil:
			r.Status = CannotTell
			if f.ScoreSessionsErr != nil {
				r.Missing = append(r.Missing, readErr("agent_predictions", f.ScoreSessionsErr))
			}
			if f.OptionDaysErr != nil {
				r.Missing = append(r.Missing, readErr("options_chain_snapshots", f.OptionDaysErr))
			}
		case sc >= VolScorecardSessions && oc >= VolOptionSessions:
			r.Status = Met
		default:
			r.Status = NotMet
		}
		rows = append(rows, r)
	}
	return rows
}

// ShadowRows returns the two informational shadow-measurement rows (never counted as decisions).
func ShadowRows(f Facts) []Row {
	readErr := func(what string, err error) string { return fmt.Sprintf("%s could not be read: %v", what, err) }
	v := f.VolShadow
	if v.Agent == "" {
		v.Agent = scorecard.AgentVolatilityShadow
		v.Verdict = scorecard.VerdictInsufficient
	}
	volRow := Row{
		Decision:  scorecard.AgentVolatilityShadow,
		Condition: "shadow measurement only (no vote, no weight, no trade)",
		Numbers:   []string{fmt.Sprintf("n=%d, verdict=%s", v.N, v.Verdict)},
		Status:    Shadow,
	}
	nums := make([]string, 0, len(scorecard.AllDayTypes))
	if len(f.DayTypeSummary) == 0 {
		for _, t := range scorecard.AllDayTypes {
			nums = append(nums, fmt.Sprintf("%s: 0", t))
		}
	} else {
		for _, d := range f.DayTypeSummary {
			nums = append(nums, fmt.Sprintf("%s: %d", d.DayType, d.Sessions))
		}
	}
	dtRow := Row{
		Decision:  "Scored sessions by day type",
		Condition: "metadata breakdown only (expiry / event / other / unknown)",
		Numbers:   nums,
		Status:    Shadow,
	}
	if f.DayTypesErr != nil {
		dtRow.Missing = []string{readErr("session_day_types", f.DayTypesErr)}
	}
	return []Row{volRow, dtRow}
}

// RunWithShadow gathers, evaluates the 6 pending decisions plus the 2 shadow measurement rows, and prints them.
func RunWithShadow(ctx context.Context, src Source, approvalsPath string, w io.Writer, asJSON bool, now time.Time) ([]Row, error) {
	f := Gather(ctx, src, approvalsPath, now)
	rows := append(Evaluate(f, now), ShadowRows(f)...)
	return rows, Write(w, rows, asJSON, now)
}

// CountMet is the number of decisions whose condition is met.
func CountMet(rows []Row) int {
	n := 0
	for _, r := range rows {
		if r.Status == Met {
			n++
		}
	}
	return n
}

func countDecisions(rows []Row) int {
	n := 0
	for _, r := range rows {
		if r.Status != Shadow {
			n++
		}
	}
	return n
}

// DailyLine is the one line for the 15:45 Telegram message.
func DailyLine(rows []Row) string {
	return fmt.Sprintf("Pending decisions: %d of %d preconditions MET (lvhub decisions-status for details).", CountMet(rows), countDecisions(rows))
}

// Write prints the rows as text or JSON.
func Write(w io.Writer, rows []Row, asJSON bool, now time.Time) error {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"generated_at": now.UTC().Format(time.RFC3339), "met": CountMet(rows), "decisions": rows})
	}
	// A failing writer fails every write, so the last write's error, returned below, reports it.
	fmt.Fprintf(w, "LVHub pending decisions, %s IST (stored data only; nothing is switched)\n\n", now.In(ist).Format("2006-01-02 15:04"))
	for _, r := range rows {
		fmt.Fprintf(w, "%-30s %s\n", r.Decision, r.Status)
		fmt.Fprintf(w, "  condition: %s\n", r.Condition)
		for _, n := range r.Numbers {
			fmt.Fprintf(w, "  - %s\n", n)
		}
		for _, m := range r.Missing {
			fmt.Fprintf(w, "  missing: %s\n", m)
		}
		fmt.Fprintln(w)
	}
	_, err := fmt.Fprintf(w, "%d of %d MET\n", CountMet(rows), countDecisions(rows))
	return err
}

// Run gathers, evaluates and prints. It only reads.
func Run(ctx context.Context, src Source, approvalsPath string, w io.Writer, asJSON bool, now time.Time) ([]Row, error) {
	rows := Evaluate(Gather(ctx, src, approvalsPath, now), now)
	return rows, Write(w, rows, asJSON, now)
}
