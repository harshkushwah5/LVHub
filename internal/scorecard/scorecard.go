// Package scorecard keeps score of LVHub's agents: every fresh prediction is written to the
// agent_predictions ledger, scored against what NIFTY / BANKNIFTY did 30 minutes later and at the
// session close, and summarised per agent with an honest verdict.
//
// The scoring rules below are fixed by the 2026-12-20 spec and are not to be tuned. The verdict
// thresholds are sample-size floors, not evidence of an edge.
package scorecard

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// Horizons.
const (
	Horizon30m   = "30m"
	HorizonClose = "close"
)

// Outcomes stored in outcome_30m / outcome_close.
const (
	OutCorrect  = "correct"
	OutWrong    = "wrong"
	OutFlat     = "flat"
	OutUnscored = "unscored"
	OutNeutral  = "neutral" // a neutral prediction gets no outcome
)

// Scoring rules (fixed; do not tune).
const (
	Horizon30mOffset = 30 * time.Minute
	Window30m        = 3 * time.Minute // the later spot must be within 3 minutes of cycle_at + 30 min
	Flat30mPct       = 0.05            // |move| < 0.05% is flat at 30 minutes
	FlatClosePct     = 0.10            // |move| < 0.10% is flat at the close
	MinN30m          = 100             // verdict floor: fewer decisive rows is "insufficient sample"
	MinNClose        = 40
)

// Verdicts.
const (
	VerdictInsufficient = "insufficient sample"
	VerdictSkill        = "skill"
	VerdictNoEvidence   = "no evidence of skill"
)

var ist = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Kolkata"); err == nil && loc != nil {
		return loc
	}
	return time.FixedZone("IST", 5*3600+30*60)
}()

func istClock(day time.Time, h, m int) time.Time {
	d := day.In(ist)
	return time.Date(d.Year(), d.Month(), d.Day(), h, m, 0, 0, ist)
}

// closeWindow is [15:20, 15:31) IST on the prediction's day: the "15:20 to 15:30" cycles.
func closeWindow(cycleAt time.Time) (time.Time, time.Time) {
	return istClock(cycleAt, 15, 20), istClock(cycleAt, 15, 31)
}

// Outcome scores one prediction: move = (later - spot) / spot, in percent.
func Outcome(direction string, spot, later, flatPct float64) (float64, string) {
	if spot <= 0 || later <= 0 {
		return 0, OutUnscored
	}
	move := (later - spot) / spot * 100
	switch {
	case direction != "bullish" && direction != "bearish":
		return move, OutNeutral
	case math.Abs(move) < flatPct:
		return move, OutFlat
	case (move > 0) == (direction == "bullish"):
		return move, OutCorrect
	default:
		return move, OutWrong
	}
}

// Pick30m returns the spot of the cycle closest to cycleAt + 30 min, within 3 minutes either way.
func Pick30m(cycleAt time.Time, spots []storage.SpotPoint) (storage.SpotPoint, bool) {
	target := cycleAt.Add(Horizon30mOffset)
	var best storage.SpotPoint
	bestGap := time.Duration(math.MaxInt64)
	found := false
	for _, p := range spots {
		gap := p.CycleAt.Sub(target)
		if gap < 0 {
			gap = -gap
		}
		if gap > Window30m || p.Spot <= 0 {
			continue
		}
		if gap < bestGap || (gap == bestGap && p.CycleAt.Before(best.CycleAt)) {
			best, bestGap, found = p, gap, true
		}
	}
	return best, found
}

// PickClose returns the last cycle spot between 15:20 and 15:30 IST on the prediction's day.
func PickClose(cycleAt time.Time, spots []storage.SpotPoint) (storage.SpotPoint, bool) {
	from, to := closeWindow(cycleAt)
	var best storage.SpotPoint
	found := false
	for _, p := range spots {
		if p.Spot <= 0 || p.CycleAt.Before(from) || !p.CycleAt.Before(to) {
			continue
		}
		if !found || p.CycleAt.After(best.CycleAt) {
			best, found = p, true
		}
	}
	return best, found
}

// Store is what the ledger needs from storage.
type Store interface {
	InsertAgentPredictions(ctx context.Context, rows []storage.AgentPrediction) (int, error)
	UnscoredAgentPredictions(ctx context.Context, before time.Time) ([]storage.AgentPrediction, error)
	CycleSpots(ctx context.Context, symbol string, from, to time.Time) ([]storage.SpotPoint, error)
	UpdateAgentPredictionScore(ctx context.Context, p storage.AgentPrediction) error
	AgentPredictionsSince(ctx context.Context, since time.Time) ([]storage.AgentPrediction, error)
}

// Ledger writes and scores predictions. Every method logs and swallows its own failures: a
// recording step never blocks or changes a research cycle.
type Ledger struct {
	store Store
}

// NewLedger builds a Ledger over store.
func NewLedger(store Store) *Ledger { return &Ledger{store: store} }

func (l *Ledger) guard(what string) {
	if r := recover(); r != nil {
		log.Warn().Interface("panic", r).Str("step", what).Msg("scorecard step panicked; cycle continues")
	}
}

// Record writes one cycle's predictions.
func (l *Ledger) Record(ctx context.Context, rows []storage.AgentPrediction) {
	if l == nil || l.store == nil || len(rows) == 0 {
		return
	}
	defer l.guard("record")
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := l.store.InsertAgentPredictions(cctx, rows); err != nil {
		log.Warn().Err(err).Msg("scorecard: writing predictions failed; cycle continues")
	}
}

// ScoreMatured scores every row whose horizon has passed by now. Returns rows updated.
func (l *Ledger) ScoreMatured(ctx context.Context, now time.Time) int {
	if l == nil || l.store == nil {
		return 0
	}
	defer l.guard("score")
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pending, err := l.store.UnscoredAgentPredictions(cctx, now.Add(-(Horizon30mOffset + Window30m)))
	if err != nil {
		log.Warn().Err(err).Msg("scorecard: reading unscored predictions failed")
		return 0
	}
	spotCache := map[string][]storage.SpotPoint{}
	spotsFor := func(symbol string, from time.Time) []storage.SpotPoint {
		key := symbol + "|" + from.In(ist).Format("2006-01-02")
		if s, ok := spotCache[key]; ok {
			return s
		}
		dayStart := istClock(from, 0, 0)
		s, err := l.store.CycleSpots(cctx, symbol, dayStart, dayStart.Add(24*time.Hour))
		if err != nil {
			log.Warn().Err(err).Str("symbol", symbol).Msg("scorecard: reading cycle spots failed")
		}
		spotCache[key] = s
		return s
	}
	updated := 0
	for _, p := range pending {
		changed := ScoreRow(&p, now, spotsFor(p.Symbol, p.CycleAt))
		if !changed {
			continue
		}
		if err := l.store.UpdateAgentPredictionScore(cctx, p); err != nil {
			log.Warn().Err(err).Int64("id", p.ID).Msg("scorecard: saving a score failed")
			continue
		}
		updated++
	}
	return updated
}

// ScoreRow fills whichever horizons have matured by now, from the same day's cycle spots.
// It reports whether anything changed. Never uses a price from outside the window.
func ScoreRow(p *storage.AgentPrediction, now time.Time, spots []storage.SpotPoint) bool {
	if p.Agent == AgentVolatilityShadow {
		return ScoreVolatilityRow(p, now, spots)
	}
	changed := false
	str := func(s string) *string { return &s }
	f := func(v float64) *float64 { return &v }
	if p.Outcome30m == nil && !now.Before(p.CycleAt.Add(Horizon30mOffset+Window30m)) {
		changed = true
		if p.Spot == nil {
			p.Outcome30m = str(OutUnscored)
		} else if sp, ok := Pick30m(p.CycleAt, spots); ok {
			move, out := Outcome(p.Direction, *p.Spot, sp.Spot, Flat30mPct)
			p.Spot30m, p.Move30mPct, p.Outcome30m = f(sp.Spot), f(move), str(out)
		} else {
			p.Outcome30m = str(OutUnscored)
		}
	}
	_, closeEnd := closeWindow(p.CycleAt)
	if p.OutcomeClose == nil && !now.Before(closeEnd) {
		changed = true
		if p.Spot == nil {
			p.OutcomeClose = str(OutUnscored)
		} else if sp, ok := PickClose(p.CycleAt, spots); ok {
			move, out := Outcome(p.Direction, *p.Spot, sp.Spot, FlatClosePct)
			p.SpotClose, p.MoveClosePct, p.OutcomeClose = f(sp.Spot), f(move), str(out)
		} else {
			p.OutcomeClose = str(OutUnscored)
		}
	}
	if changed && p.Outcome30m != nil && p.OutcomeClose != nil {
		t := now.UTC()
		p.ScoredAt = &t
	}
	return changed
}

// Wilson returns the Wilson score 95% interval for hits out of n.
func Wilson(hits, n int) (float64, float64) {
	if n <= 0 {
		return math.NaN(), math.NaN()
	}
	const z = 1.959963984540054
	p := float64(hits) / float64(n)
	nn := float64(n)
	den := 1 + z*z/nn
	centre := (p + z*z/(2*nn)) / den
	half := z * math.Sqrt(p*(1-p)/nn+z*z/(4*nn*nn)) / den
	return math.Max(0, centre-half), math.Min(1, centre+half)
}

// Tercile is the hit rate within one third of the agent's own confidence range.
type Tercile struct {
	ConfFrom float64 `json:"confidence_from"`
	ConfTo   float64 `json:"confidence_to"`
	N        int     `json:"n"`
	Hits     int     `json:"hits"`
	HitRate  float64 `json:"hit_rate"`
}

// Line is one scorecard row: (agent, agent_version, symbol, horizon).
type Line struct {
	Agent         string    `json:"agent"`
	AgentVersion  string    `json:"agent_version"`
	Symbol        string    `json:"symbol"`
	Horizon       string    `json:"horizon"`
	N             int       `json:"n"`
	Hits          int       `json:"hits"`
	HitRate       float64   `json:"hit_rate"`
	WilsonLow     float64   `json:"wilson_low"`
	WilsonHigh    float64   `json:"wilson_high"`
	Flat          int       `json:"flat"`
	Unscored      int       `json:"unscored"`
	Pending       int       `json:"pending"`
	Coverage      float64   `json:"coverage"`
	Days          int       `json:"days"`
	AlwaysBullish float64   `json:"always_bullish_hit_rate"`
	AlwaysBearish float64   `json:"always_bearish_hit_rate"`
	Calibration   []Tercile `json:"calibration"`
	Verdict       string    `json:"verdict"`
}

func nonNeutral(p storage.AgentPrediction) bool {
	return p.Direction == "bullish" || p.Direction == "bearish"
}

// Sample30m picks, per IST day, the first non-neutral prediction in each half-hour block from
// 09:30 to 15:00 (rows must be of one agent, version and symbol). Predictions 5 minutes apart with
// a 30-minute horizon overlap almost entirely, so only these count.
func Sample30m(rows []storage.AgentPrediction) []storage.AgentPrediction {
	sorted := append([]storage.AgentPrediction(nil), rows...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].CycleAt.Before(sorted[j].CycleAt) })
	seen := map[string]bool{}
	var out []storage.AgentPrediction
	for _, p := range sorted {
		if !nonNeutral(p) {
			continue
		}
		loc := p.CycleAt.In(ist)
		mins := loc.Hour()*60 + loc.Minute()
		if mins < 9*60+30 || mins >= 15*60 {
			continue
		}
		key := fmt.Sprintf("%s|%d", loc.Format("2006-01-02"), (mins-(9*60+30))/30)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	return out
}

// SampleClose picks, per IST day, the first non-neutral prediction at or after 10:00.
func SampleClose(rows []storage.AgentPrediction) []storage.AgentPrediction {
	sorted := append([]storage.AgentPrediction(nil), rows...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].CycleAt.Before(sorted[j].CycleAt) })
	seen := map[string]bool{}
	var out []storage.AgentPrediction
	for _, p := range sorted {
		if !nonNeutral(p) {
			continue
		}
		loc := p.CycleAt.In(ist)
		if loc.Hour() < 10 {
			continue
		}
		day := loc.Format("2006-01-02")
		if seen[day] {
			continue
		}
		seen[day] = true
		out = append(out, p)
	}
	return out
}

type decisive struct {
	conf    float64
	correct bool
	up      bool
}

// Summarise builds one Line from the rows of one (agent, version, symbol) for one horizon.
func Summarise(rows []storage.AgentPrediction, horizon string) Line {
	var l Line
	if len(rows) == 0 {
		return l
	}
	l.Agent, l.AgentVersion, l.Symbol, l.Horizon = rows[0].Agent, rows[0].AgentVersion, rows[0].Symbol, horizon
	nonNeutralCount := 0
	for _, p := range rows {
		if nonNeutral(p) {
			nonNeutralCount++
		}
	}
	l.Coverage = float64(nonNeutralCount) / float64(len(rows))

	sample := Sample30m(rows)
	minN := MinN30m
	if horizon == HorizonClose {
		sample = SampleClose(rows)
		minN = MinNClose
	}
	days := map[string]bool{}
	var dec []decisive
	for _, p := range sample {
		out, move := p.Outcome30m, p.Move30mPct
		if horizon == HorizonClose {
			out, move = p.OutcomeClose, p.MoveClosePct
		}
		if out == nil {
			l.Pending++
			continue
		}
		days[p.CycleAt.In(ist).Format("2006-01-02")] = true
		switch *out {
		case OutFlat:
			l.Flat++
		case OutUnscored:
			l.Unscored++
		case OutCorrect, OutWrong:
			c := 0.0
			if p.Confidence != nil {
				c = *p.Confidence
			}
			dec = append(dec, decisive{conf: c, correct: *out == OutCorrect, up: move != nil && *move > 0})
		}
	}
	l.Days = len(days)
	l.N = len(dec)
	ups := 0
	for _, d := range dec {
		if d.correct {
			l.Hits++
		}
		if d.up {
			ups++
		}
	}
	if l.N > 0 {
		l.HitRate = float64(l.Hits) / float64(l.N)
		l.WilsonLow, l.WilsonHigh = Wilson(l.Hits, l.N)
		// The same rows under "always bullish" / "always bearish" (flat rows are already excluded).
		l.AlwaysBullish = float64(ups) / float64(l.N)
		l.AlwaysBearish = float64(l.N-ups) / float64(l.N)
	}
	l.Calibration = terciles(dec)
	switch {
	case l.N < minN:
		l.Verdict = VerdictInsufficient
	case l.WilsonLow > 0.5 && l.WilsonLow > math.Max(l.AlwaysBullish, l.AlwaysBearish):
		l.Verdict = VerdictSkill
	default:
		l.Verdict = VerdictNoEvidence
	}
	return l
}

func terciles(dec []decisive) []Tercile {
	if len(dec) < 3 {
		return nil
	}
	s := append([]decisive(nil), dec...)
	sort.SliceStable(s, func(i, j int) bool { return s[i].conf < s[j].conf })
	out := make([]Tercile, 0, 3)
	for k := 0; k < 3; k++ {
		lo, hi := k*len(s)/3, (k+1)*len(s)/3
		part := s[lo:hi]
		t := Tercile{ConfFrom: part[0].conf, ConfTo: part[len(part)-1].conf, N: len(part)}
		for _, d := range part {
			if d.correct {
				t.Hits++
			}
		}
		t.HitRate = float64(t.Hits) / float64(t.N)
		out = append(out, t)
	}
	return out
}

// Build groups rows by (agent, version, symbol) and summarises both horizons, sorted.
func Build(rows []storage.AgentPrediction) []Line {
	groups := map[string][]storage.AgentPrediction{}
	for _, p := range rows {
		if p.Agent == AgentVolatilityShadow {
			continue // scored separately with its own baselines; never appears as a directional agent
		}
		k := p.Agent + "\x00" + p.AgentVersion + "\x00" + p.Symbol
		groups[k] = append(groups[k], p)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []Line
	for _, k := range keys {
		out = append(out, Summarise(groups[k], Horizon30m), Summarise(groups[k], HorizonClose))
	}
	return out
}

// Load reads the last `days` days of predictions and builds the scorecard.
func Load(ctx context.Context, store Store, days int, now time.Time) ([]Line, error) {
	if days <= 0 {
		days = 30
	}
	rows, err := store.AgentPredictionsSince(ctx, now.AddDate(0, 0, -days))
	if err != nil {
		return nil, err
	}
	return Build(rows), nil
}

func pct(x float64) string {
	if math.IsNaN(x) {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", x*100)
}

// FormatTable renders the scorecard for the terminal.
func FormatTable(lines []Line, days int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "LVHub agent scorecard, last %d days (non-overlapping predictions only)\n", days)
	fmt.Fprintf(&b, "%-18s %-10s %-9s %-5s %5s %5s %6s %-11s %5s %5s %6s %5s %5s %5s  %s\n",
		"agent", "version", "symbol", "hor", "n", "hits", "hit", "wilson95", "flat", "unsc", "cover", "days", "bull", "bear", "verdict")
	for _, l := range lines {
		ci := "-"
		if l.N > 0 {
			ci = pct(l.WilsonLow) + "-" + pct(l.WilsonHigh)
		}
		hit, bull, bear := "-", "-", "-"
		if l.N > 0 {
			hit, bull, bear = pct(l.HitRate), pct(l.AlwaysBullish), pct(l.AlwaysBearish)
		}
		fmt.Fprintf(&b, "%-18s %-10s %-9s %-5s %5d %5d %6s %-11s %5d %5d %6s %5d %5s %5s  %s\n",
			l.Agent, l.AgentVersion, l.Symbol, l.Horizon, l.N, l.Hits, hit, ci, l.Flat, l.Unscored, pct(l.Coverage), l.Days, bull, bear, l.Verdict)
		if len(l.Calibration) == 3 {
			parts := make([]string, 0, 3)
			for _, t := range l.Calibration {
				parts = append(parts, fmt.Sprintf("conf %.2f-%.2f: %s of %d", t.ConfFrom, t.ConfTo, pct(t.HitRate), t.N))
			}
			fmt.Fprintf(&b, "%-18s   calibration  %s\n", "", strings.Join(parts, " | "))
		}
	}
	if len(lines) == 0 {
		b.WriteString("(no predictions recorded yet)\n")
	}
	b.WriteString("Verdicts: n < 100 (30m) or < 40 (close) is an insufficient sample; \"skill\" needs the Wilson lower bound above 50% and above always-bullish/always-bearish on the same rows.\n")
	return b.String()
}

// DailyLines is one line per agent for the 30-minute NIFTY horizon, for the 15:45 message.
func DailyLines(lines []Line) []string {
	var out []string
	for _, l := range lines {
		if l.Horizon != Horizon30m || l.Symbol != "NIFTY" {
			continue
		}
		if l.N == 0 {
			out = append(out, fmt.Sprintf("%s (%s): no scored 30m calls yet", l.Agent, l.AgentVersion))
			continue
		}
		out = append(out, fmt.Sprintf("%s (%s): %d/%d right at 30m, %s (95%% %s-%s), always-bull %s: %s",
			l.Agent, l.AgentVersion, l.Hits, l.N, pct(l.HitRate), pct(l.WilsonLow), pct(l.WilsonHigh), pct(l.AlwaysBullish), l.Verdict))
	}
	return out
}
