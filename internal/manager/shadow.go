package manager

import (
	"context"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/ops"
	"github.com/harshkushwah5/LVHub/internal/scorecard"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// ShadowStore is the persistence interface required by the shadow measurement recorder.
type ShadowStore interface {
	UpsertSessionDayType(ctx context.Context, d storage.SessionDayType) error
	IncrementShadowSkip(ctx context.Context, sessionDate, metric, reason string) error
	NearestNiftyExpiry(ctx context.Context, day string) (*time.Time, error)
	LatestATMIV(ctx context.Context, symbol string, spot float64, asOf time.Time) (storage.ATMIVQuote, error)
	CycleSpots(ctx context.Context, symbol string, from, to time.Time) ([]storage.SpotPoint, error)
}

var shadowIST = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Kolkata"); err == nil && loc != nil {
		return loc
	}
	return time.FixedZone("IST", 5*3600+30*60)
}()

// shadowRecorder records volatility_shadow predictions and session_day_types metadata.
// It is strictly read-only with respect to consensus, ScoredAgents, the gate, and paper trading.
type shadowRecorder struct {
	store        ShadowStore
	calendarPath string

	mu          sync.Mutex
	recordedDay string
}

// AttachShadowRecorder enables recording of volatility_shadow and session_day_types in shadow.
func (m *ResearchManager) AttachShadowRecorder(store ShadowStore, calendarPath string) {
	if store == nil {
		return
	}
	m.shadow = &shadowRecorder{store: store, calendarPath: calendarPath}
}

func (sr *shadowRecorder) recordCycle(ctx context.Context, cycleAt time.Time, niftySpot float64, ledger *scorecard.Ledger) {
	if sr == nil || sr.store == nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	dayIST := cycleAt.In(shadowIST).Format("2006-01-02")
	sr.recordDayTypeOnce(cctx, cycleAt, dayIST)
	sr.recordVolatilityShadow(cctx, cycleAt, dayIST, niftySpot, ledger)
}

func (sr *shadowRecorder) recordDayTypeOnce(ctx context.Context, cycleAt time.Time, dayIST string) {
	sr.mu.Lock()
	already := sr.recordedDay == dayIST
	sr.mu.Unlock()
	if already {
		return
	}
	events, calErr := scorecard.LoadEventCalendar(sr.calendarPath)
	calendarOK := calErr == nil
	if calErr != nil {
		log.Warn().Err(calErr).Str("calendar_path", sr.calendarPath).Msg("shadow: event calendar unavailable; storing unknown unless expiry day")
	}
	exp, err := sr.store.NearestNiftyExpiry(ctx, dayIST)
	if err != nil {
		log.Warn().Err(err).Msg("shadow: nearest NIFTY expiry lookup failed")
	}
	dayType, eventTag := scorecard.ClassifyDayType(cycleAt, exp, events, calendarOK)
	rec := storage.SessionDayType{
		SessionDate:   dayIST,
		DayType:       dayType,
		NearestExpiry: exp,
		EventTag:      eventTag,
		CalendarOK:    calendarOK,
		RecordedAt:    cycleAt.UTC(),
	}
	if err := sr.store.UpsertSessionDayType(ctx, rec); err != nil {
		log.Warn().Err(err).Str("day", dayIST).Msg("shadow: storing session day type failed")
		return
	}
	sr.mu.Lock()
	sr.recordedDay = dayIST
	sr.mu.Unlock()
}

func (sr *shadowRecorder) recordVolatilityShadow(ctx context.Context, cycleAt time.Time, dayIST string, spot float64, ledger *scorecard.Ledger) {
	if ledger == nil || spot <= 0 {
		return
	}
	ivQuote, err := sr.store.LatestATMIV(ctx, "NIFTY", spot, cycleAt)
	if err != nil {
		log.Warn().Err(err).Msg("shadow: ATM IV lookup failed")
		sr.bumpSkip(ctx, dayIST, scorecard.SkipMissingATMIV)
		return
	}
	if !ivQuote.Found || ivQuote.IV <= 0 {
		sr.bumpSkip(ctx, dayIST, scorecard.SkipMissingATMIV)
		return
	}
	if cycleAt.Sub(ivQuote.CapturedAt) > scorecard.VolIVMaxAge {
		sr.bumpSkip(ctx, dayIST, scorecard.SkipStaleATMIV)
		return
	}
	// Current session and previous 5 calendar days (captures previous trading session across weekends/holidays).
	dayStart := time.Date(cycleAt.In(shadowIST).Year(), cycleAt.In(shadowIST).Month(), cycleAt.In(shadowIST).Day(), 0, 0, 0, 0, shadowIST)
	spots, err := sr.store.CycleSpots(ctx, "NIFTY", dayStart.AddDate(0, 0, -5), cycleAt)
	if err != nil {
		log.Warn().Err(err).Msg("shadow: loading NIFTY cycle spots failed")
		sr.bumpSkip(ctx, dayIST, scorecard.SkipInsufficientHistory)
		return
	}
	moves := scorecard.Completed30mMoves(spots, cycleAt, scorecard.VolHistoryLimit)
	if len(moves) == 0 {
		sr.bumpSkip(ctx, dayIST, scorecard.SkipInsufficientHistory)
		return
	}
	pred, implied, forecast := scorecard.PredictVolatilityShadow(spot, ivQuote.IV, moves)
	conf := 0.5
	if implied > 0 {
		ratio := forecast / implied
		if ratio > 1 {
			ratio = 1 / ratio
		}
		conf = 1 - ratio // higher when forecast and implied diverge
	}
	prevOutcome := ""
	if moves[len(moves)-1] > implied {
		prevOutcome = scorecard.VolPredLarger
	} else {
		prevOutcome = scorecard.VolPredSmaller
	}
	s := spot
	row := storage.AgentPrediction{
		CycleAt:      cycleAt.UTC().Truncate(time.Second),
		Agent:        scorecard.AgentVolatilityShadow,
		AgentVersion: scorecard.VolatilityShadowVersion,
		Build:        ops.Version,
		Symbol:       "NIFTY",
		Direction:    pred,
		Confidence:   &conf,
		Spot:         &s,
		Details: map[string]any{
			"implied_move":        implied,
			"forecast_move":       forecast,
			"atm_iv":              ivQuote.IV,
			"history_periods":     len(moves),
			"prev_period_outcome": prevOutcome,
		},
	}
	ledger.Record(ctx, []storage.AgentPrediction{row})
}

func (sr *shadowRecorder) bumpSkip(ctx context.Context, dayIST, reason string) {
	if err := sr.store.IncrementShadowSkip(ctx, dayIST, scorecard.AgentVolatilityShadow, reason); err != nil {
		log.Warn().Err(err).Str("reason", reason).Msg("shadow: incrementing skip counter failed")
	}
}
