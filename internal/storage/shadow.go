package storage

import (
	"context"
	"time"
)

// SessionDayType records the metadata classification of one IST trading session.
type SessionDayType struct {
	SessionDate   string     `json:"session_date"`
	DayType       string     `json:"day_type"`
	NearestExpiry *time.Time `json:"nearest_expiry,omitempty"`
	EventTag      string     `json:"event_tag"`
	CalendarOK    bool       `json:"calendar_ok"`
	RecordedAt    time.Time  `json:"recorded_at"`
}

// ShadowSkipCount records how many times a shadow measurement skipped writing a row for a reason.
type ShadowSkipCount struct {
	SessionDate string `json:"session_date"`
	Metric      string `json:"metric"`
	Reason      string `json:"reason"`
	Count       int    `json:"count"`
}

// ATMIVQuote is the latest ATM implied volatility snapshot for a symbol.
type ATMIVQuote struct {
	IV         float64
	CapturedAt time.Time
	Found      bool
}

// UpsertSessionDayType stores a session's day type once (first cycle wins on conflict).
func (s *Store) UpsertSessionDayType(ctx context.Context, d SessionDayType) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO session_day_types (session_date, day_type, nearest_expiry, event_tag, calendar_ok, recorded_at)
		 VALUES ($1::date, $2, $3, $4, $5, $6)
		 ON CONFLICT (session_date) DO NOTHING`,
		d.SessionDate, d.DayType, d.NearestExpiry, d.EventTag, d.CalendarOK, d.RecordedAt)
	return err
}

// SessionDayTypes returns all recorded session day types ordered by date.
func (s *Store) SessionDayTypes(ctx context.Context) ([]SessionDayType, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT to_char(session_date, 'YYYY-MM-DD'), day_type, nearest_expiry, event_tag, calendar_ok, recorded_at
		 FROM session_day_types ORDER BY session_date`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionDayType
	for rows.Next() {
		var d SessionDayType
		if err := rows.Scan(&d.SessionDate, &d.DayType, &d.NearestExpiry, &d.EventTag, &d.CalendarOK, &d.RecordedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// IncrementShadowSkip increments the skip counter for (day, metric, reason).
func (s *Store) IncrementShadowSkip(ctx context.Context, sessionDate, metric, reason string) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO shadow_skip_counts (session_date, metric, reason, count, updated_at)
		 VALUES ($1::date, $2, $3, 1, NOW())
		 ON CONFLICT (session_date, metric, reason)
		 DO UPDATE SET count = shadow_skip_counts.count + 1, updated_at = NOW()`,
		sessionDate, metric, reason)
	return err
}

// ShadowSkipCountsSince returns aggregated skip counts per reason for a metric from sessionDate on.
func (s *Store) ShadowSkipCountsSince(ctx context.Context, metric string, since time.Time) (map[string]int, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT reason, SUM(count)::int FROM shadow_skip_counts
		 WHERE metric = $1 AND session_date >= $2::date
		 GROUP BY reason`, metric, since.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var reason string
		var cnt int
		if err := rows.Scan(&reason, &cnt); err != nil {
			return nil, err
		}
		out[reason] = cnt
	}
	return out, rows.Err()
}

// NearestNiftyExpiry returns the earliest NIFTY option expiry >= day from options_chain_snapshots.
func (s *Store) NearestNiftyExpiry(ctx context.Context, day string) (*time.Time, error) {
	var exp *time.Time
	err := s.Pool.QueryRow(ctx,
		`SELECT MIN(expiry) FROM options_chain_snapshots
		 WHERE symbol = 'NIFTY' AND expiry >= $1::date`, day).Scan(&exp)
	if err != nil {
		return nil, err
	}
	return exp, nil
}

// LatestATMIV fetches the mean decimal IV of the nearest-expiry ATM CE/PE rows for symbol at the
// latest snapshot captured at or before asOf. Returns Found=false when no row has iv > 0.
func (s *Store) LatestATMIV(ctx context.Context, symbol string, spot float64, asOf time.Time) (ATMIVQuote, error) {
	var capturedAt *time.Time
	err := s.Pool.QueryRow(ctx,
		`SELECT MAX(captured_at) FROM options_chain_snapshots
		 WHERE symbol = $1 AND captured_at <= $2`, symbol, asOf).Scan(&capturedAt)
	if err != nil || capturedAt == nil {
		return ATMIVQuote{}, err
	}
	day := asOf.Format("2006-01-02")
	var atmIV *float64
	err = s.Pool.QueryRow(ctx,
		`WITH nearest AS (
			SELECT MIN(expiry) AS exp FROM options_chain_snapshots
			WHERE symbol = $1 AND captured_at = $2 AND expiry >= $3::date
		), atm_strike AS (
			SELECT o.strike FROM options_chain_snapshots o, nearest n
			WHERE o.symbol = $1 AND o.captured_at = $2 AND o.expiry = n.exp
			ORDER BY ABS(o.strike - $4) ASC, o.strike ASC
			LIMIT 1
		)
		SELECT AVG(o.iv) FROM options_chain_snapshots o, nearest n, atm_strike a
		WHERE o.symbol = $1 AND o.captured_at = $2 AND o.expiry = n.exp AND o.strike = a.strike AND o.iv > 0`,
		symbol, *capturedAt, day, spot).Scan(&atmIV)
	if err != nil {
		return ATMIVQuote{}, err
	}
	if atmIV == nil || *atmIV <= 0 {
		return ATMIVQuote{CapturedAt: *capturedAt, Found: false}, nil
	}
	return ATMIVQuote{IV: *atmIV, CapturedAt: *capturedAt, Found: true}, nil
}
