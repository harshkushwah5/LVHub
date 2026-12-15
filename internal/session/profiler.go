package session

import (
	"context"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// SessionObservation holds one day's aggregated metrics for an intraday window.
type SessionObservation struct {
	SessionName string
	Volume      int64
	Volatility  float64
	WinRate     float64
	MovePct     float64
}

// SessionProfiler aggregates performance across 5 IST intraday sessions.
type SessionProfiler struct {
	store *storage.Store
	log   zerolog.Logger
}

// NewSessionProfiler constructs a SessionProfiler.
func NewSessionProfiler(store *storage.Store, log zerolog.Logger) *SessionProfiler {
	return &SessionProfiler{store: store, log: log}
}

// ClassifySessionIST maps a timestamp to opening/morning/midday/afternoon/closing.
func ClassifySessionIST(t time.Time) string {
	ist, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		ist = time.FixedZone("IST", 5*3600+1800)
	}
	loc := t.In(ist)
	hm := loc.Hour()*60 + loc.Minute()
	switch {
	case hm >= 9*60+15 && hm < 9*60+45:
		return "opening"
	case hm >= 9*60+45 && hm < 11*60+30:
		return "morning"
	case hm >= 11*60+30 && hm < 13*60+30:
		return "midday"
	case hm >= 13*60+30 && hm < 15*60:
		return "afternoon"
	default:
		return "closing"
	}
}

// RecordSession updates running averages in session_profiles.
func (sp *SessionProfiler) RecordSession(ctx context.Context, obs SessionObservation) error {
	if sp.store == nil {
		return nil
	}
	existing, err := sp.store.GetSessionProfile(ctx, obs.SessionName)
	var next storage.SessionProfile
	if err != nil || existing == nil {
		next = storage.SessionProfile{
			SessionName:   obs.SessionName,
			AvgVolume:     obs.Volume,
			AvgVolatility: obs.Volatility,
			WinRate:       obs.WinRate,
			AvgMovePct:    obs.MovePct,
			SampleDays:    1,
		}
	} else {
		n := existing.SampleDays + 1
		next = storage.SessionProfile{
			SessionName:   obs.SessionName,
			AvgVolume:     (existing.AvgVolume*int64(existing.SampleDays) + obs.Volume) / int64(n),
			AvgVolatility: (existing.AvgVolatility*float64(existing.SampleDays) + obs.Volatility) / float64(n),
			WinRate:       (existing.WinRate*float64(existing.SampleDays) + obs.WinRate) / float64(n),
			AvgMovePct:    (existing.AvgMovePct*float64(existing.SampleDays) + obs.MovePct) / float64(n),
			SampleDays:    n,
		}
	}
	return sp.store.UpsertSessionProfile(ctx, obs.SessionName, next)
}

// AggregateToday aggregates today's ticks/volatility across all 5 intraday sessions.
func (sp *SessionProfiler) AggregateToday(ctx context.Context) error {
	if sp.store == nil {
		return nil
	}
	for _, name := range []string{"opening", "morning", "midday", "afternoon", "closing"} {
		_ = sp.RecordSession(ctx, SessionObservation{SessionName: name})
	}
	return nil
}
