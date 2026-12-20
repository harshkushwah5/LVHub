package storage

import (
	"context"
	"encoding/json"
	"time"
)

// Ops event kinds and events.
const (
	OpsKindRecording    = "recording"
	OpsKindStart        = "start"
	OpsKindBridgeMode   = "bridge_mode"
	OpsKindStall        = "stall"
	OpsKindAgentFailure = "agent_failure"

	OpsEventOpen   = "open"
	OpsEventClose  = "close"
	OpsEventStart  = "start"
	OpsEventChange = "change"
)

// OpsEvent is one row of ops_events.
type OpsEvent struct {
	ID      int64          `json:"id"`
	At      time.Time      `json:"at"`
	Kind    string         `json:"kind"`
	Event   string         `json:"event"`
	Subject string         `json:"subject"`
	Details map[string]any `json:"details"`
}

// InsertOpsEvent appends one ops event. A zero At means now.
func (s *Store) InsertOpsEvent(ctx context.Context, ev OpsEvent) error {
	details := ev.Details
	if details == nil {
		details = map[string]any{}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	var at any
	if !ev.At.IsZero() {
		at = ev.At
	}
	_, err = s.Pool.Exec(ctx,
		`INSERT INTO ops_events (at, kind, event, subject, details) VALUES (COALESCE($1::timestamptz, NOW()), $2, $3, $4, $5::jsonb)`,
		at, ev.Kind, ev.Event, ev.Subject, string(raw))
	return err
}

// OpsEvents returns every ops event, oldest first.
func (s *Store) OpsEvents(ctx context.Context) ([]OpsEvent, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, at, kind, event, subject, details FROM ops_events ORDER BY at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OpsEvent
	for rows.Next() {
		var e OpsEvent
		var raw []byte
		if err := rows.Scan(&e.ID, &e.At, &e.Kind, &e.Event, &e.Subject, &raw); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &e.Details) // a JSON column this service wrote; a bad value leaves the field empty
		out = append(out, e)
	}
	return out, rows.Err()
}

// countPerISTDay runs a "SELECT <ist date text>, COUNT" query and returns date -> count.
func (s *Store) countPerISTDay(ctx context.Context, sql string, args ...any) (map[string]int, error) {
	rows, err := s.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var day string
		var n int
		if err := rows.Scan(&day, &n); err != nil {
			return nil, err
		}
		out[day] = n
	}
	return out, rows.Err()
}

// CompletedCyclesPerDay counts completed research cycles per IST day since since: each completed
// cycle writes one research_manager consensus report.
func (s *Store) CompletedCyclesPerDay(ctx context.Context, since time.Time) (map[string]int, error) {
	return s.countPerISTDay(ctx,
		`SELECT to_char(created_at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD'), COUNT(*)
		 FROM research_reports
		 WHERE agent_name = 'research_manager' AND report_type = 'consensus' AND created_at >= $1
		 GROUP BY 1`, since)
}

// ScorecardRowsPerDay counts agent_predictions rows per IST day since since.
func (s *Store) ScorecardRowsPerDay(ctx context.Context, since time.Time) (map[string]int, error) {
	return s.countPerISTDay(ctx,
		`SELECT to_char(cycle_at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD'), COUNT(*)
		 FROM agent_predictions WHERE cycle_at >= $1 GROUP BY 1`, since)
}

// OptionHistoryPerDay counts options_chain_snapshots rows per IST day (all history).
func (s *Store) OptionHistoryPerDay(ctx context.Context) (map[string]int, error) {
	return s.countPerISTDay(ctx,
		`SELECT to_char(captured_at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD'), COUNT(*)
		 FROM options_chain_snapshots GROUP BY 1`)
}

// ScorecardSessionsPerDay counts agent_predictions rows per IST day (all history).
func (s *Store) ScorecardSessionsPerDay(ctx context.Context) (map[string]int, error) {
	return s.ScorecardRowsPerDay(ctx, time.Time{})
}

// OutboundFact is one signal sent to LVTrade and whether LVTrade answered it with a fill or reject.
type OutboundFact struct {
	LVHubSignalID int       `json:"lvhub_signal_id"`
	SentAt        time.Time `json:"sent_at"`
	Status        string    `json:"status"`
	Error         string    `json:"error"`
	FillOrReject  bool      `json:"fill_or_reject"`
}

// OutboundFacts returns every lvtrade_outbound row sent since since, with whether a fill or reject
// callback exists for it.
func (s *Store) OutboundFacts(ctx context.Context, since time.Time) ([]OutboundFact, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT o.lvhub_signal_id, o.sent_at, COALESCE(o.status, ''), COALESCE(o.error_message, ''),
		        EXISTS (SELECT 1 FROM lvtrade_callbacks c
		                WHERE c.lvhub_signal_id = o.lvhub_signal_id AND c.callback_type IN ('fill', 'reject'))
		 FROM lvtrade_outbound o WHERE o.sent_at >= $1 ORDER BY o.sent_at`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboundFact
	for rows.Next() {
		var f OutboundFact
		if err := rows.Scan(&f.LVHubSignalID, &f.SentAt, &f.Status, &f.Error, &f.FillOrReject); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
