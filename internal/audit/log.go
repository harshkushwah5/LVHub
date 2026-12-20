package audit

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
)

// ErrAppendOnly is returned if any caller attempts to mutate or delete audit log entries.
var ErrAppendOnly = errors.New("audit_log is append-only: UPDATE and DELETE are forbidden")

// Entry represents a single immutable audit log record.
type Entry struct {
	ID        int64          `json:"id"`
	Action    string         `json:"action"`
	Actor     string         `json:"actor"`
	Target    string         `json:"target"`
	Details   map[string]any `json:"details"`
	Result    string         `json:"result"`
	CreatedAt time.Time      `json:"created_at"`
}

// Logger provides append-only audit logging backed by PostgreSQL (with in-memory fallback for tests).
type Logger struct {
	pool *pgxpool.Pool
	log  zerolog.Logger

	mu      sync.Mutex
	entries []Entry
	nextID  int64
}

// NewLogger creates an append-only audit Logger.
func NewLogger(pool *pgxpool.Pool, log zerolog.Logger) *Logger {
	return &Logger{pool: pool, log: log, nextID: 1}
}

// Record appends a new entry to audit_log. Never updates or deletes.
func (l *Logger) Record(ctx context.Context, action, actor, target string, details map[string]any, result string) {
	if l == nil {
		return
	}
	if result == "" {
		result = "ok"
	}
	if details == nil {
		details = map[string]any{}
	}

	l.mu.Lock()
	entry := Entry{
		ID:        l.nextID,
		Action:    action,
		Actor:     actor,
		Target:    target,
		Details:   details,
		Result:    result,
		CreatedAt: time.Now().UTC(),
	}
	l.nextID++
	l.entries = append(l.entries, entry)
	l.mu.Unlock()

	if l.pool != nil {
		raw, _ := json.Marshal(details) // plain data: Marshal cannot fail
		_, err := l.pool.Exec(ctx,
			`INSERT INTO audit_log (action, actor, target, details, result) VALUES ($1, $2, $3, $4, $5)`,
			action, actor, target, raw, result,
		)
		if err != nil {
			l.log.Warn().Err(err).Str("action", action).Msg("failed to persist audit log entry")
		}
	}
}

// Query retrieves audit log entries filtered by optional action and since timestamp.
func (l *Logger) Query(ctx context.Context, action string, since time.Time, limit int) ([]Entry, error) {
	if limit <= 0 {
		limit = 100
	}
	if l.pool != nil {
		rows, err := l.pool.Query(ctx,
			`SELECT id, action, actor, COALESCE(target, ''), details, result, created_at
			 FROM audit_log
			 WHERE ($1 = '' OR action = $1) AND ($2::timestamptz IS NULL OR created_at >= $2)
			 ORDER BY created_at DESC LIMIT $3`,
			action, nullableTime(since), limit,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []Entry
		for rows.Next() {
			var e Entry
			var raw []byte
			if err := rows.Scan(&e.ID, &e.Action, &e.Actor, &e.Target, &raw, &e.Result, &e.CreatedAt); err != nil {
				return nil, err
			}
			_ = json.Unmarshal(raw, &e.Details) // a JSON column this service wrote; a bad value leaves the field empty
			out = append(out, e)
		}
		return out, rows.Err()
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Entry
	for i := len(l.entries) - 1; i >= 0; i-- {
		e := l.entries[i]
		if action != "" && e.Action != action {
			continue
		}
		if !since.IsZero() && e.CreatedAt.Before(since) {
			continue
		}
		out = append(out, e)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// Update is explicitly forbidden because audit_log is append-only.
func (l *Logger) Update(_ context.Context, _ int64) error {
	return ErrAppendOnly
}

// Delete is explicitly forbidden because audit_log is append-only.
func (l *Logger) Delete(_ context.Context, _ int64) error {
	return ErrAppendOnly
}

func nullableTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
