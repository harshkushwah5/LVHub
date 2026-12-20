package eventbus

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
)

// PGBus implements persistent pub/sub via events_log + PostgreSQL LISTEN/NOTIFY.
type PGBus struct {
	pool *pgxpool.Pool
	log  zerolog.Logger
}

// NewPGBus constructs a PGBus.
func NewPGBus(pool *pgxpool.Pool, log zerolog.Logger) *PGBus {
	return &PGBus{pool: pool, log: log}
}

// Publish inserts the event into events_log and emits pg_notify(eventType, jsonPayload).
func (b *PGBus) Publish(ctx context.Context, eventType string, payload map[string]any) error {
	if b.pool == nil {
		return nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := b.pool.Exec(ctx, `INSERT INTO events_log (event_type, payload) VALUES ($1, $2::jsonb)`, eventType, string(raw)); err != nil {
		return err
	}
	_, err = b.pool.Exec(ctx, `SELECT pg_notify($1, $2)`, eventType, string(raw))
	return err
}
