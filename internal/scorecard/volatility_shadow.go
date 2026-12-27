package scorecard

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// Volatility shadow constants (fixed by docs/DECISIONS.md section 5).
const (
	AgentVolatilityShadow   = "volatility_shadow"
	VolatilityShadowVersion = "2026-12-27"
	VolHalfLife             = 6.0
	VolHistoryLimit         = 20
	VolIVMaxAge             = 15 * time.Minute
	VolPredLarger           = "larger"
	VolPredSmaller          = "smaller"

	SkipMissingATMIV        = "missing_atm_iv"
	SkipStaleATMIV          = "stale_atm_iv"
	SkipInsufficientHistory = "insufficient_history"
)

// ImpliedMove30m returns spot * atmIV * sqrt(30 / (252 * 375)).
// atmIV must be a decimal (e.g. 0.14 for 14%).
func ImpliedMove30m(spot, atmIV float64) float64 {
	if spot <= 0 || atmIV <= 0 {
		return 0
	}
	return spot * atmIV * math.Sqrt(30.0/(252.0*375.0))
}

// EWMAMean computes the exponentially weighted mean of values ordered oldest -> newest,
// with weight 0.5^(age/halfLife) where age is (len-1-i).
func EWMAMean(values []float64, halfLife float64) float64 {
	if len(values) == 0 || halfLife <= 0 {
		return 0
	}
	decay := math.Pow(0.5, 1.0/halfLife)
	var weightedSum, weightTotal float64
	w := 1.0
	for i := len(values) - 1; i >= 0; i-- {
		weightedSum += w * values[i]
		weightTotal += w
		w *= decay
	}
	if weightTotal == 0 {
		return 0
	}
	return weightedSum / weightTotal
}

// Completed30mMoves extracts up to limit absolute 30-minute spot moves (|last - first| within each
// non-overlapping half-hour block 09:30-15:00 IST) strictly before the block containing now,
// ordered oldest -> newest.
func Completed30mMoves(spots []storage.SpotPoint, now time.Time, limit int) []float64 {
	if limit <= 0 || len(spots) == 0 {
		return nil
	}
	sorted := append([]storage.SpotPoint(nil), spots...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].CycleAt.Before(sorted[j].CycleAt) })

	nowLoc := now.In(ist)
	nowDay := nowLoc.Format("2006-01-02")
	nowMins := nowLoc.Hour()*60 + nowLoc.Minute()
	nowBlock := (nowMins - (9*60 + 30)) / 30

	type bucket struct {
		key   string
		first float64
		last  float64
		count int
	}
	var order []string
	buckets := map[string]*bucket{}
	for _, p := range sorted {
		if p.Spot <= 0 || !p.CycleAt.Before(now) {
			continue
		}
		loc := p.CycleAt.In(ist)
		mins := loc.Hour()*60 + loc.Minute()
		if mins < 9*60+30 || mins >= 15*60 {
			continue
		}
		day := loc.Format("2006-01-02")
		block := (mins - (9*60 + 30)) / 30
		if day == nowDay && block >= nowBlock {
			continue // block not completed yet
		}
		key := fmt.Sprintf("%s|%02d", day, block)
		b, ok := buckets[key]
		if !ok {
			b = &bucket{key: key, first: p.Spot, last: p.Spot, count: 1}
			buckets[key] = b
			order = append(order, key)
			continue
		}
		b.last = p.Spot
		b.count++
	}
	sort.Strings(order)
	var moves []float64
	for _, k := range order {
		b := buckets[k]
		if b.count < 2 {
			continue
		}
		moves = append(moves, math.Abs(b.last-b.first))
	}
	if len(moves) > limit {
		moves = moves[len(moves)-limit:]
	}
	return moves
}

// PredictVolatilityShadow compares EWMA forecast move against 30m implied move.
func PredictVolatilityShadow(spot, atmIV float64, absMoves []float64) (pred string, implied, forecast float64) {
	implied = ImpliedMove30m(spot, atmIV)
	forecast = EWMAMean(absMoves, VolHalfLife)
	if forecast > implied {
		return VolPredLarger, implied, forecast
	}
	return VolPredSmaller, implied, forecast
}

func detailFloat(d map[string]any, key string) (float64, bool) {
	if d == nil {
		return 0, false
	}
	v, ok := d[key]
	if !ok {
		return 0, false
	}
	f, ok := v.(float64)
	return f, ok
}

func detailString(d map[string]any, key string) string {
	if d == nil {
		return ""
	}
	s, _ := d[key].(string)
	return s
}

// ScoreVolatilityRow scores a volatility_shadow ledger row on the 30-minute horizon against its
// recorded implied_move.
func ScoreVolatilityRow(p *storage.AgentPrediction, now time.Time, spots []storage.SpotPoint) bool {
	if p.Outcome30m != nil || now.Before(p.CycleAt.Add(Horizon30mOffset+Window30m)) {
		return false
	}
	str := func(s string) *string { return &s }
	f := func(v float64) *float64 { return &v }
	implied, ok := detailFloat(p.Details, "implied_move")
	if p.Spot == nil || !ok || implied <= 0 {
		p.Outcome30m = str(OutUnscored)
		p.OutcomeClose = str(OutNeutral)
		t := now.UTC()
		p.ScoredAt = &t
		return true
	}
	sp, found := Pick30m(p.CycleAt, spots)
	if !found {
		p.Outcome30m = str(OutUnscored)
		p.OutcomeClose = str(OutNeutral)
		t := now.UTC()
		p.ScoredAt = &t
		return true
	}
	actualAbs := math.Abs(sp.Spot - *p.Spot)
	pctMove := (sp.Spot - *p.Spot) / *p.Spot * 100
	var out string
	switch {
	case actualAbs == implied:
		out = OutFlat
	case (actualAbs > implied) == (p.Direction == VolPredLarger):
		out = OutCorrect
	default:
		out = OutWrong
	}
	p.Spot30m, p.Move30mPct, p.Outcome30m = f(sp.Spot), f(pctMove), str(out)
	p.OutcomeClose = str(OutNeutral)
	t := now.UTC()
	p.ScoredAt = &t
	return true
}

// VolatilityLine summarises volatility_shadow alongside its three baselines.
type VolatilityLine struct {
	Agent         string  `json:"agent"`
	AgentVersion  string  `json:"agent_version"`
	Symbol        string  `json:"symbol"`
	Horizon       string  `json:"horizon"`
	N             int     `json:"n"`
	Hits          int     `json:"hits"`
	HitRate       float64 `json:"hit_rate"`
	WilsonLow     float64 `json:"wilson_low"`
	WilsonHigh    float64 `json:"wilson_high"`
	Flat          int     `json:"flat"`
	Unscored      int     `json:"unscored"`
	Pending       int     `json:"pending"`
	Days          int     `json:"days"`
	AlwaysLarger  float64 `json:"always_larger_hit_rate"`
	AlwaysSmaller float64 `json:"always_smaller_hit_rate"`
	SameAsPrev    float64 `json:"same_as_prev_hit_rate"`
	Verdict       string  `json:"verdict"`
}

// SampleVolatility30m picks the first volatility_shadow row per 30-minute block (09:30-15:00 IST).
func SampleVolatility30m(rows []storage.AgentPrediction) []storage.AgentPrediction {
	sorted := append([]storage.AgentPrediction(nil), rows...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].CycleAt.Before(sorted[j].CycleAt) })
	seen := map[string]bool{}
	var out []storage.AgentPrediction
	for _, p := range sorted {
		if p.Agent != AgentVolatilityShadow {
			continue
		}
		if p.Direction != VolPredLarger && p.Direction != VolPredSmaller {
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

// SummariseVolatility builds the VolatilityLine from all agent_predictions rows (filtering to
// volatility_shadow internally). Verdict rules match directional agents.
func SummariseVolatility(rows []storage.AgentPrediction) VolatilityLine {
	l := VolatilityLine{
		Agent:        AgentVolatilityShadow,
		AgentVersion: VolatilityShadowVersion,
		Symbol:       "NIFTY",
		Horizon:      Horizon30m,
		Verdict:      VerdictInsufficient,
	}
	sample := SampleVolatility30m(rows)
	days := map[string]bool{}
	var largerActual, prevCorrect, prevTotal int
	var prevActual string

	for _, p := range sample {
		if p.AgentVersion != "" {
			l.AgentVersion = p.AgentVersion
		}
		if p.Outcome30m == nil {
			l.Pending++
			continue
		}
		days[p.CycleAt.In(ist).Format("2006-01-02")] = true
		switch *p.Outcome30m {
		case OutFlat:
			l.Flat++
		case OutUnscored:
			l.Unscored++
		case OutCorrect, OutWrong:
			l.N++
			correct := *p.Outcome30m == OutCorrect
			if correct {
				l.Hits++
			}
			actualLarger := (p.Direction == VolPredLarger && correct) || (p.Direction == VolPredSmaller && !correct)
			if actualLarger {
				largerActual++
			}
			actualLabel := VolPredSmaller
			if actualLarger {
				actualLabel = VolPredLarger
			}
			baselinePrev := detailString(p.Details, "prev_period_outcome")
			if baselinePrev == "" {
				baselinePrev = prevActual
			}
			if baselinePrev == VolPredLarger || baselinePrev == VolPredSmaller {
				prevTotal++
				if baselinePrev == actualLabel {
					prevCorrect++
				}
			}
			prevActual = actualLabel
		}
	}
	l.Days = len(days)
	if l.N > 0 {
		l.HitRate = float64(l.Hits) / float64(l.N)
		l.WilsonLow, l.WilsonHigh = Wilson(l.Hits, l.N)
		l.AlwaysLarger = float64(largerActual) / float64(l.N)
		l.AlwaysSmaller = float64(l.N-largerActual) / float64(l.N)
		if prevTotal > 0 {
			l.SameAsPrev = float64(prevCorrect) / float64(prevTotal)
		}
	}
	bestBase := math.Max(l.AlwaysLarger, math.Max(l.AlwaysSmaller, l.SameAsPrev))
	switch {
	case l.N < MinN30m:
		l.Verdict = VerdictInsufficient
	case l.WilsonLow > 0.5 && l.WilsonLow > bestBase:
		l.Verdict = VerdictSkill
	default:
		l.Verdict = VerdictNoEvidence
	}
	return l
}

// FormatVolatilityTable renders the shadow volatility forecast section for lvhub scorecard.
func FormatVolatilityTable(v VolatilityLine, skips map[string]int) string {
	var b strings.Builder
	b.WriteString("\nVolatility forecast in shadow (no vote, no trade):\n")
	b.WriteString(fmt.Sprintf("%-18s %-10s %-6s %-4s %5s %5s %6s %-11s %7s %7s %7s  %s\n",
		"agent", "version", "symbol", "hor", "n", "hits", "hit", "wilson95", "always+", "always-", "prev", "verdict"))
	if v.N == 0 {
		b.WriteString(fmt.Sprintf("%-18s %-10s %-6s %-4s %5d %5d %6s %-11s %7s %7s %7s  %s\n",
			v.Agent, v.AgentVersion, v.Symbol, v.Horizon, 0, 0, "-", "-", "-", "-", "-", v.Verdict))
	} else {
		ci := pct(v.WilsonLow) + "-" + pct(v.WilsonHigh)
		b.WriteString(fmt.Sprintf("%-18s %-10s %-6s %-4s %5d %5d %6s %-11s %7s %7s %7s  %s\n",
			v.Agent, v.AgentVersion, v.Symbol, v.Horizon, v.N, v.Hits, pct(v.HitRate), ci,
			pct(v.AlwaysLarger), pct(v.AlwaysSmaller), pct(v.SameAsPrev), v.Verdict))
	}
	if len(skips) > 0 {
		keys := make([]string, 0, len(skips))
		for k := range skips {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s=%d", k, skips[k]))
		}
		b.WriteString("  skipped cycles: " + strings.Join(parts, ", ") + "\n")
	}
	return b.String()
}
