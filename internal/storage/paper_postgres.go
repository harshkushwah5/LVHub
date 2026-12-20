package storage

import (
	"context"
	"encoding/json"
	"time"
)

// OpenPaperPosition inserts a new paper position and returns its ID.
func (s *Store) OpenPaperPosition(ctx context.Context, pos PaperPosition) (int, error) {
	metaJSON, err := json.Marshal(pos.Metadata)
	if err != nil {
		return 0, err
	}
	if pos.Status == "" {
		pos.Status = "open"
	}
	if pos.Lots <= 0 {
		pos.Lots = 1
	}
	var sigID *int
	if pos.SignalID > 0 {
		sigID = &pos.SignalID
	}
	var id int
	err = s.Pool.QueryRow(
		ctx,
		`INSERT INTO paper_positions
		 (signal_id, symbol, option_type, strike, expiry, entry_premium, lot_size, lots, stop_loss, target, current_premium, unrealized_pnl, realized_pnl, status, opened_at, metadata)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		 RETURNING id`,
		sigID, pos.Symbol, pos.OptionType, pos.Strike, pos.Expiry.Format("2006-01-02"),
		pos.EntryPremium, pos.LotSize, pos.Lots, pos.StopLoss, pos.Target,
		pos.CurrentPremium, pos.UnrealizedPnL, pos.RealizedPnL, pos.Status, pos.OpenedAt, metaJSON,
	).Scan(&id)
	return id, err
}

// GetOpenPaperPositions returns all paper positions with status = 'open'.
func (s *Store) GetOpenPaperPositions(ctx context.Context) ([]PaperPosition, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, COALESCE(signal_id, 0), symbol, option_type, strike, expiry, entry_premium, lot_size, lots,
		        stop_loss, target, current_premium, unrealized_pnl, realized_pnl, status,
		        opened_at, closed_at, COALESCE(close_reason, ''), COALESCE(exit_premium, 0), last_tick_at, metadata
		 FROM paper_positions
		 WHERE status = 'open'
		 ORDER BY opened_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPaperPositions(rows)
}

// GetPaperPosition returns a single paper position by ID.
func (s *Store) GetPaperPosition(ctx context.Context, id int) (*PaperPosition, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, COALESCE(signal_id, 0), symbol, option_type, strike, expiry, entry_premium, lot_size, lots,
		        stop_loss, target, current_premium, unrealized_pnl, realized_pnl, status,
		        opened_at, closed_at, COALESCE(close_reason, ''), COALESCE(exit_premium, 0), last_tick_at, metadata
		 FROM paper_positions
		 WHERE id = $1`,
		id,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, err := scanPaperPositions(rows)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	return &out[0], nil
}

// UpdatePaperPositionTick updates current_premium, unrealized_pnl, and last_tick_at.
func (s *Store) UpdatePaperPositionTick(ctx context.Context, id int, currentPremium, unrealizedPnL float64, lastTickAt time.Time) error {
	_, err := s.Pool.Exec(
		ctx,
		`UPDATE paper_positions
		 SET current_premium = $1, unrealized_pnl = $2, last_tick_at = $3
		 WHERE id = $4`,
		currentPremium, unrealizedPnL, lastTickAt, id,
	)
	return err
}

// UpdatePaperPositionSL updates stop_loss for an open paper position.
func (s *Store) UpdatePaperPositionSL(ctx context.Context, id int, newSL float64) error {
	_, err := s.Pool.Exec(
		ctx,
		`UPDATE paper_positions SET stop_loss = $1 WHERE id = $2`,
		newSL, id,
	)
	return err
}

// ClosePaperPosition marks a paper position closed with realized P&L and reason.
func (s *Store) ClosePaperPosition(ctx context.Context, id int, exitPremium, realizedPnL float64, status, reason string, closedAt time.Time) error {
	_, err := s.Pool.Exec(
		ctx,
		`UPDATE paper_positions
		 SET exit_premium = $1, current_premium = $1, realized_pnl = $2, unrealized_pnl = 0,
		     status = $3, close_reason = $4, closed_at = $5
		 WHERE id = $6`,
		exitPremium, realizedPnL, status, reason, closedAt, id,
	)
	return err
}

// RecordPaperTick appends a tick snapshot to paper_position_ticks.
func (s *Store) RecordPaperTick(ctx context.Context, tick PaperPositionTick) error {
	if tick.TickAt.IsZero() {
		tick.TickAt = time.Now().UTC()
	}
	_, err := s.Pool.Exec(
		ctx,
		`INSERT INTO paper_position_ticks (position_id, premium, underlying_spot, iv, pnl, tick_at)
		 VALUES ($1,$2,$3,$4,$5,$6)`,
		tick.PositionID, tick.Premium, tick.UnderlyingSpot, tick.IV, tick.PnL, tick.TickAt,
	)
	return err
}

// GetPaperPositionTicks returns ticks for a position ordered by tick_at DESC.
func (s *Store) GetPaperPositionTicks(ctx context.Context, positionID int, limit int) ([]PaperPositionTick, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, position_id, premium, COALESCE(underlying_spot, 0), COALESCE(iv, 0), COALESCE(pnl, 0), tick_at
		 FROM paper_position_ticks
		 WHERE position_id = $1
		 ORDER BY tick_at DESC LIMIT $2`,
		positionID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PaperPositionTick
	for rows.Next() {
		var tk PaperPositionTick
		if err := rows.Scan(&tk.ID, &tk.PositionID, &tk.Premium, &tk.UnderlyingSpot, &tk.IV, &tk.PnL, &tk.TickAt); err != nil {
			return nil, err
		}
		out = append(out, tk)
	}
	return out, rows.Err()
}

// GetPaperPositionsSince returns all paper positions opened since `since` ordered by opened_at DESC.
func (s *Store) GetPaperPositionsSince(ctx context.Context, since time.Time) ([]PaperPosition, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, COALESCE(signal_id, 0), symbol, option_type, strike, expiry, entry_premium, lot_size, lots,
		        stop_loss, target, current_premium, unrealized_pnl, realized_pnl, status,
		        opened_at, closed_at, COALESCE(close_reason, ''), COALESCE(exit_premium, 0), last_tick_at, metadata
		 FROM paper_positions
		 WHERE opened_at >= $1
		 ORDER BY opened_at DESC`,
		since,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPaperPositions(rows)
}

func scanPaperPositions(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]PaperPosition, error) {
	var out []PaperPosition
	for rows.Next() {
		var p PaperPosition
		var metaBytes []byte
		if err := rows.Scan(
			&p.ID, &p.SignalID, &p.Symbol, &p.OptionType, &p.Strike, &p.Expiry,
			&p.EntryPremium, &p.LotSize, &p.Lots, &p.StopLoss, &p.Target,
			&p.CurrentPremium, &p.UnrealizedPnL, &p.RealizedPnL, &p.Status,
			&p.OpenedAt, &p.ClosedAt, &p.CloseReason, &p.ExitPremium, &p.LastTickAt, &metaBytes,
		); err != nil {
			return nil, err
		}
		if len(metaBytes) > 0 {
			_ = json.Unmarshal(metaBytes, &p.Metadata) // a JSON column this service wrote; a bad value leaves the field empty
		}
		if p.Metadata == nil {
			p.Metadata = map[string]any{}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ClosePaperPositionWithReality closes a paper position with real LVTrade P&L and marks it closed_by_lvtrade.
func (s *Store) ClosePaperPositionWithReality(ctx context.Context, positionID int, exitPremium, realizedPnL float64, reason string, closedAt time.Time) error {
	if closedAt.IsZero() {
		closedAt = time.Now().UTC()
	}
	_, err := s.Pool.Exec(
		ctx,
		`UPDATE paper_positions
		 SET exit_premium = $1, current_premium = $1, realized_pnl = $2, unrealized_pnl = 0,
		     status = 'closed_by_lvtrade', close_reason = $3, closed_at = $4
		 WHERE id = $5`,
		exitPremium, realizedPnL, reason, closedAt, positionID,
	)
	return err
}
