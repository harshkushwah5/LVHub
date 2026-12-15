package eventbus

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
)

// PGEvent represents a notification received via PostgreSQL LISTEN/NOTIFY.
type PGEvent struct {
	Channel string         `json:"channel"`
	Payload map[string]any `json:"payload"`
}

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

// Listen acquires a dedicated pgx connection, executes LISTEN, and yields PGEvents until ctx is done.
func (b *PGBus) Listen(ctx context.Context, eventType string) (<-chan PGEvent, error) {
	if b.pool == nil {
		return nil, fmt.Errorf("pgx pool is nil")
	}
	conn, err := b.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, "LISTEN "+eventType); err != nil {
		conn.Release()
		return nil, err
	}

	out := make(chan PGEvent, 32)
	go func() {
		defer close(out)
		defer func() {
			unlistenCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, _ = conn.Exec(unlistenCtx, "UNLISTEN "+eventType)
			cancel()
			conn.Release()
		}()

		for {
			notif, waitErr := conn.Conn().WaitForNotification(ctx)
			if waitErr != nil {
				return
			}
			var payload map[string]any
			_ = json.Unmarshal([]byte(notif.Payload), &payload)
			select {
			case out <- PGEvent{Channel: notif.Channel, Payload: payload}:
			default:
			}
		}
	}()
	return out, nil
}
