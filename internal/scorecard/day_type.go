package scorecard

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// Session day types (docs/DECISIONS.md section 6).
const (
	DayTypeExpiry  = "expiry"
	DayTypeEvent   = "event"
	DayTypeOther   = "other"
	DayTypeUnknown = "unknown"
)

// AllDayTypes lists the canonical display order.
var AllDayTypes = []string{DayTypeExpiry, DayTypeEvent, DayTypeOther, DayTypeUnknown}

// LoadEventCalendar reads LVTrade's calendar file and returns YYYY-MM-DD -> event tag.
// Returns an error if path is empty, missing, unreadable, or unparseable; callers must store
// DayTypeUnknown and never guess.
func LoadEventCalendar(path string) (map[string]string, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("calendar path not configured")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read calendar %s: %w", path, err)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, fmt.Errorf("calendar file %s is empty", path)
	}
	out := map[string]string{}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if err := parseJSONCalendar(raw, out); err != nil {
			return nil, fmt.Errorf("parse calendar JSON %s: %w", path, err)
		}
		return out, nil
	}
	// Fallback: CSV / plain lines (YYYY-MM-DD[,tag]).
	sc := bufio.NewScanner(strings.NewReader(trimmed))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, ",", 2)
		date := strings.TrimSpace(parts[0])
		if strings.EqualFold(date, "date") {
			continue
		}
		if _, err := time.Parse("2006-01-02", date); err != nil {
			continue
		}
		tag := "event"
		if len(parts) > 1 && strings.TrimSpace(parts[1]) != "" {
			tag = strings.TrimSpace(parts[1])
		}
		out[date] = tag
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func parseJSONCalendar(raw []byte, out map[string]string) error {
	// Shape 1: {"2026-12-29": "RBI MPC", ...}
	var direct map[string]string
	if err := json.Unmarshal(raw, &direct); err == nil {
		for k, v := range direct {
			if _, perr := time.Parse("2006-01-02", k); perr == nil && strings.TrimSpace(v) != "" {
				out[k] = strings.TrimSpace(v)
			}
		}
		return nil
	}
	type item struct {
		Date  string `json:"date"`
		Tag   string `json:"tag"`
		Name  string `json:"name"`
		Title string `json:"title"`
		Event string `json:"event"`
	}
	tagOf := func(it item) string {
		for _, s := range []string{it.Tag, it.Name, it.Title, it.Event} {
			if strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		return "event"
	}
	// Shape 2: [{"date": "2026-12-29", "tag": "Budget"}, ...]
	var list []item
	if err := json.Unmarshal(raw, &list); err == nil {
		for _, it := range list {
			if _, perr := time.Parse("2006-01-02", it.Date); perr == nil {
				out[it.Date] = tagOf(it)
			}
		}
		return nil
	}
	// Shape 3: {"events": [...]}
	var wrapped struct {
		Events []item `json:"events"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil {
		for _, it := range wrapped.Events {
			if _, perr := time.Parse("2006-01-02", it.Date); perr == nil {
				out[it.Date] = tagOf(it)
			}
		}
		return nil
	}
	return fmt.Errorf("unrecognized JSON calendar shape")
}

// ClassifyDayType determines a session's day type from nearest NIFTY expiry and event calendar.
// Precedence: expiry > event > unknown (when calendarOK is false) > other.
func ClassifyDayType(day time.Time, nearestExpiry *time.Time, events map[string]string, calendarOK bool) (dayType, eventTag string) {
	dayStr := day.In(ist).Format("2006-01-02")
	var tag string
	if calendarOK && events != nil {
		tag = events[dayStr]
	}
	if nearestExpiry != nil && nearestExpiry.Format("2006-01-02") == dayStr {
		return DayTypeExpiry, tag
	}
	if !calendarOK {
		return DayTypeUnknown, ""
	}
	if tag != "" {
		return DayTypeEvent, tag
	}
	return DayTypeOther, ""
}

// DayTypeSummary aggregates scored sessions and decisive 30m directional predictions per day type.
type DayTypeSummary struct {
	DayType  string  `json:"day_type"`
	Sessions int     `json:"sessions"`
	N        int     `json:"n"`
	Hits     int     `json:"hits"`
	HitRate  float64 `json:"hit_rate"`
}

// BreakdownByDayType groups scored sessions and 30m NIFTY directional rows by stored session day type.
// Sessions without a stored row in dayTypes count under "unknown".
func BreakdownByDayType(rows []storage.AgentPrediction, dayTypes []storage.SessionDayType) []DayTypeSummary {
	typeByDay := map[string]string{}
	for _, dt := range dayTypes {
		typeByDay[dt.SessionDate] = dt.DayType
	}
	byTypeSessions := map[string]map[string]bool{}
	byTypeRows := map[string][]storage.AgentPrediction{}
	for _, t := range AllDayTypes {
		byTypeSessions[t] = map[string]bool{}
	}
	// Group directional rows by (dayType, agent, version, symbol) for non-overlapping sampling.
	type key struct{ dt, agent, ver, sym string }
	grouped := map[key][]storage.AgentPrediction{}
	for _, p := range rows {
		if p.Agent == AgentVolatilityShadow {
			continue
		}
		if p.Outcome30m == nil {
			continue
		}
		day := p.CycleAt.In(ist).Format("2006-01-02")
		dt := typeByDay[day]
		if dt == "" {
			dt = DayTypeUnknown
		}
		if _, ok := byTypeSessions[dt]; !ok {
			byTypeSessions[dt] = map[string]bool{}
		}
		byTypeSessions[dt][day] = true
		byTypeRows[dt] = append(byTypeRows[dt], p)
		k := key{dt, p.Agent, p.AgentVersion, p.Symbol}
		grouped[k] = append(grouped[k], p)
	}
	sumMap := map[string]*DayTypeSummary{}
	for _, t := range AllDayTypes {
		sumMap[t] = &DayTypeSummary{DayType: t, Sessions: len(byTypeSessions[t])}
	}
	for k, group := range grouped {
		sm, ok := sumMap[k.dt]
		if !ok {
			sm = &DayTypeSummary{DayType: k.dt, Sessions: len(byTypeSessions[k.dt])}
			sumMap[k.dt] = sm
		}
		for _, p := range Sample30m(group) {
			if p.Outcome30m == nil {
				continue
			}
			switch *p.Outcome30m {
			case OutCorrect:
				sm.N++
				sm.Hits++
			case OutWrong:
				sm.N++
			}
		}
	}
	out := make([]DayTypeSummary, 0, len(sumMap))
	for _, t := range AllDayTypes {
		sm := sumMap[t]
		if sm.N > 0 {
			sm.HitRate = float64(sm.Hits) / float64(sm.N)
		}
		out = append(out, *sm)
	}
	// Include any unexpected day type sorted at the end.
	var extra []string
	for t := range sumMap {
		if t != DayTypeExpiry && t != DayTypeEvent && t != DayTypeOther && t != DayTypeUnknown {
			extra = append(extra, t)
		}
	}
	sort.Strings(extra)
	for _, t := range extra {
		sm := sumMap[t]
		if sm.N > 0 {
			sm.HitRate = float64(sm.Hits) / float64(sm.N)
		}
		out = append(out, *sm)
	}
	return out
}

// FormatDayTypeBreakdown renders the day-type section for lvhub scorecard.
func FormatDayTypeBreakdown(rows []DayTypeSummary) string {
	var b strings.Builder
	b.WriteString("\nBreakdown by day type (scored 30m non-overlapping predictions, metadata only):\n")
	b.WriteString(fmt.Sprintf("%-12s %9s %6s %6s %6s\n", "day_type", "sessions", "n", "hits", "hit"))
	for _, r := range rows {
		hit := "-"
		if r.N > 0 {
			hit = pct(r.HitRate)
		}
		b.WriteString(fmt.Sprintf("%-12s %9d %6d %6d %6s\n", r.DayType, r.Sessions, r.N, r.Hits, hit))
	}
	return b.String()
}
