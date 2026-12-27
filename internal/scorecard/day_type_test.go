package scorecard

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

func TestClassifyDayTypeAllCases(t *testing.T) {
	day := time.Date(2026, 12, 29, 9, 15, 0, 0, ist)
	expSame := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	expLater := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	events := map[string]string{"2026-12-29": "RBI MPC"}

	// Expiry takes precedence even if calendar is unreadable.
	dt, tag := ClassifyDayType(day, &expSame, nil, false)
	assert.Equal(t, DayTypeExpiry, dt)
	assert.Equal(t, "", tag)

	// Expiry keeps event tag if calendar is readable.
	dt, tag = ClassifyDayType(day, &expSame, events, true)
	assert.Equal(t, DayTypeExpiry, dt)
	assert.Equal(t, "RBI MPC", tag)

	// Event day when not expiry.
	dt, tag = ClassifyDayType(day, &expLater, events, true)
	assert.Equal(t, DayTypeEvent, dt)
	assert.Equal(t, "RBI MPC", tag)

	// Other day when calendar readable and no event.
	dt, tag = ClassifyDayType(day, &expLater, map[string]string{}, true)
	assert.Equal(t, DayTypeOther, dt)
	assert.Equal(t, "", tag)

	// Unknown when calendar unreadable and not expiry (never guess).
	dt, tag = ClassifyDayType(day, &expLater, nil, false)
	assert.Equal(t, DayTypeUnknown, dt)
	assert.Equal(t, "", tag)
}

func TestLoadEventCalendarFormatsAndErrors(t *testing.T) {
	_, err := LoadEventCalendar("")
	assert.Error(t, err)
	_, err = LoadEventCalendar(filepath.Join(t.TempDir(), "missing.json"))
	assert.Error(t, err)

	dir := t.TempDir()
	p := filepath.Join(dir, "cal.json")
	require.NoError(t, os.WriteFile(p, []byte(`{"events":[{"date":"2026-12-30","tag":"FOMC"}]}`), 0o644))
	ev, err := LoadEventCalendar(p)
	require.NoError(t, err)
	assert.Equal(t, "FOMC", ev["2026-12-30"])

	pCSV := filepath.Join(dir, "cal.csv")
	require.NoError(t, os.WriteFile(pCSV, []byte("date,tag\n2027-02-01,Budget\n"), 0o644))
	evCSV, err := LoadEventCalendar(pCSV)
	require.NoError(t, err)
	assert.Equal(t, "Budget", evCSV["2027-02-01"])
}

func TestBreakdownByDayType(t *testing.T) {
	ok, wrong := OutCorrect, OutWrong
	t1 := time.Date(2026, 12, 22, 10, 0, 0, 0, ist)
	t2 := time.Date(2026, 12, 23, 10, 0, 0, 0, ist)
	rows := []storage.AgentPrediction{
		{CycleAt: t1, Agent: "market_trend", AgentVersion: "v1", Symbol: "NIFTY", Direction: "bullish", Outcome30m: &ok},
		{CycleAt: t2, Agent: "market_trend", AgentVersion: "v1", Symbol: "NIFTY", Direction: "bearish", Outcome30m: &wrong},
		// volatility_shadow must be ignored in directional day-type breakdown.
		{CycleAt: t1, Agent: AgentVolatilityShadow, AgentVersion: "v1", Symbol: "NIFTY", Direction: VolPredLarger, Outcome30m: &ok},
	}
	dayTypes := []storage.SessionDayType{
		{SessionDate: "2026-12-22", DayType: DayTypeExpiry},
	}
	bd := BreakdownByDayType(rows, dayTypes)
	byType := map[string]DayTypeSummary{}
	for _, s := range bd {
		byType[s.DayType] = s
	}
	assert.Equal(t, 1, byType[DayTypeExpiry].Sessions)
	assert.Equal(t, 1, byType[DayTypeExpiry].N)
	assert.Equal(t, 1, byType[DayTypeExpiry].Hits)
	// Missing day-type row buckets under unknown.
	assert.Equal(t, 1, byType[DayTypeUnknown].Sessions)
	assert.Equal(t, 1, byType[DayTypeUnknown].N)
	assert.Equal(t, 0, byType[DayTypeUnknown].Hits)
}
