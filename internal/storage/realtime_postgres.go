package storage

import (
	"context"
	"time"
)

// PriceTick represents a row in price_ticks.
type PriceTick struct {
	ID       int64     `json:"id"`
	Symbol   string    `json:"symbol"`
	LTP      float64   `json:"ltp"`
	Volume   int64     `json:"volume"`
	Bid      float64   `json:"bid"`
	Ask      float64   `json:"ask"`
	TickTime time.Time `json:"tick_time"`
}

// OIChange represents a row in oi_changes.
type OIChange struct {
	ID         int64     `json:"id"`
	Symbol     string    `json:"symbol"`
	Strike     float64   `json:"strike"`
	OptionType string    `json:"option_type"`
	OldOI      int       `json:"old_oi"`
	NewOI      int       `json:"new_oi"`
	ChangePct  float64   `json:"change_pct"`
	DetectedAt time.Time `json:"detected_at"`
}

// InsertPriceTick inserts a real-time quote tick.
func (s *Store) InsertPriceTick(ctx context.Context, symbol string, ltp float64, volume int64, bid, ask float64) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO price_ticks (symbol, ltp, volume, bid, ask) VALUES ($1, $2, $3, $4, $5)`, symbol, ltp, volume, bid, ask)
	return err
}

// GetRecentTicks returns latest N ticks for symbol.
func (s *Store) GetRecentTicks(ctx context.Context, symbol string, limit int) ([]PriceTick, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, symbol, ltp, volume, COALESCE(bid, 0), COALESCE(ask, 0), tick_time FROM price_ticks WHERE symbol = $1 ORDER BY tick_time DESC LIMIT $2`, symbol, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PriceTick
	for rows.Next() {
		var t PriceTick
		if err := rows.Scan(&t.ID, &t.Symbol, &t.LTP, &t.Volume, &t.Bid, &t.Ask, &t.TickTime); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// InsertOIChange inserts an OI change alert row.
func (s *Store) InsertOIChange(ctx context.Context, symbol string, strike float64, optType string, oldOI, newOI int, changePct float64) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO oi_changes (symbol, strike, option_type, old_oi, new_oi, change_pct) VALUES ($1, $2, $3, $4, $5, $6)`, symbol, strike, optType, oldOI, newOI, changePct)
	return err
}

// GetRecentOIChanges returns OI changes since `since`.
func (s *Store) GetRecentOIChanges(ctx context.Context, symbol string, since time.Time) ([]OIChange, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, symbol, strike, option_type, old_oi, new_oi, change_pct, detected_at FROM oi_changes WHERE symbol = $1 AND detected_at >= $2 ORDER BY detected_at DESC`, symbol, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OIChange
	for rows.Next() {
		var o OIChange
		if err := rows.Scan(&o.ID, &o.Symbol, &o.Strike, &o.OptionType, &o.OldOI, &o.NewOI, &o.ChangePct, &o.DetectedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
