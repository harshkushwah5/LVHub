package storage

import (
	"context"
	"time"
)

// WatchlistItem represents a row in watchlist.
type WatchlistItem struct {
	ID          int64     `json:"id"`
	Symbol      string    `json:"symbol"`
	AddedReason string    `json:"added_reason"`
	TargetPrice float64   `json:"target_price"`
	StopLoss    float64   `json:"stop_loss"`
	Notes       string    `json:"notes"`
	IsActive    bool      `json:"is_active"`
	AddedAt     time.Time `json:"added_at"`
}

// AddToWatchlist inserts or reactivates a symbol in watchlist.
func (s *Store) AddToWatchlist(ctx context.Context, symbol, reason string, target, stopLoss float64) error {
	_, err := s.Pool.Exec(
		ctx,
		`INSERT INTO watchlist (symbol, added_reason, target_price, stop_loss, is_active)
		 VALUES ($1, $2, $3, $4, TRUE)
		 ON CONFLICT (symbol) DO UPDATE SET
			added_reason = EXCLUDED.added_reason,
			target_price = EXCLUDED.target_price,
			stop_loss = EXCLUDED.stop_loss,
			is_active = TRUE`,
		symbol, reason, target, stopLoss,
	)
	return err
}

// RemoveFromWatchlist soft-deletes a symbol by setting is_active=FALSE.
func (s *Store) RemoveFromWatchlist(ctx context.Context, symbol string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE watchlist SET is_active = FALSE WHERE symbol = $1`, symbol)
	return err
}

// GetActiveWatchlist returns all active watchlist entries.
func (s *Store) GetActiveWatchlist(ctx context.Context) ([]WatchlistItem, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, symbol, COALESCE(added_reason, ''), COALESCE(target_price, 0), COALESCE(stop_loss, 0), COALESCE(notes, ''), is_active, added_at
		 FROM watchlist WHERE is_active = TRUE ORDER BY added_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WatchlistItem
	for rows.Next() {
		var it WatchlistItem
		if err := rows.Scan(&it.ID, &it.Symbol, &it.AddedReason, &it.TargetPrice, &it.StopLoss, &it.Notes, &it.IsActive, &it.AddedAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
