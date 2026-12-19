package storage

import (
	"context"
	"encoding/json"
	"time"

	"github.com/harshkushwah5/LVHub/internal/clients"
)

// InsertOptionsSignal inserts an OptionsSignal into options_signals and returns its ID.
func (s *Store) InsertOptionsSignal(ctx context.Context, sig OptionsSignal) (int, error) {
	if sig.Context == nil {
		sig.Context = map[string]interface{}{}
	}
	rawCtx, err := json.Marshal(sig.Context)
	if err != nil {
		return 0, err
	}
	lotSize := sig.LotSize
	if lotSize <= 0 {
		lotSize = clients.ResolveLotSize(ctx, sig.Symbol, "options_signals insert")
	}
	var exp any
	if !sig.Expiry.IsZero() {
		exp = sig.Expiry.Format("2006-01-02")
	}
	var id int
	err = s.Pool.QueryRow(
		ctx,
		`INSERT INTO options_signals
		 (symbol, direction, confidence, strike, expiry, premium, lot_size, stop_loss, reason, context)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb)
		 RETURNING id`,
		sig.Symbol, sig.Direction, sig.Confidence, sig.Strike, exp,
		sig.Premium, lotSize, sig.StopLoss, sig.Reason, string(rawCtx),
	).Scan(&id)
	return id, err
}

// GetRecentOptionsSignals returns the latest N options signals (filtered by symbol if non-empty).
func (s *Store) GetRecentOptionsSignals(ctx context.Context, symbol string, limit int) ([]OptionsSignal, error) {
	if limit <= 0 {
		limit = 10
	}
	query := `SELECT id, symbol, direction, confidence, strike, COALESCE(expiry, '1970-01-01'::date),
	                 premium, lot_size, stop_loss, COALESCE(reason, ''), context, created_at
	          FROM options_signals`
	var args []any
	if symbol != "" {
		query += ` WHERE symbol = $1 ORDER BY created_at DESC LIMIT $2`
		args = []any{symbol, limit}
	} else {
		query += ` ORDER BY created_at DESC LIMIT $1`
		args = []any{limit}
	}
	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []OptionsSignal
	for rows.Next() {
		var sig OptionsSignal
		var rawCtx []byte
		if err := rows.Scan(
			&sig.ID, &sig.Symbol, &sig.Direction, &sig.Confidence, &sig.Strike, &sig.Expiry,
			&sig.Premium, &sig.LotSize, &sig.StopLoss, &sig.Reason, &rawCtx, &sig.CreatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(rawCtx, &sig.Context)
		out = append(out, sig)
	}
	return out, rows.Err()
}

// GetOptionsSignalByID fetches a single OptionsSignal by primary key.
func (s *Store) GetOptionsSignalByID(ctx context.Context, id int) (*OptionsSignal, error) {
	var sig OptionsSignal
	var rawCtx []byte
	err := s.Pool.QueryRow(
		ctx,
		`SELECT id, symbol, direction, confidence, strike, COALESCE(expiry, '1970-01-01'::date),
		        premium, lot_size, stop_loss, COALESCE(reason, ''), context, created_at
		 FROM options_signals WHERE id = $1`,
		id,
	).Scan(
		&sig.ID, &sig.Symbol, &sig.Direction, &sig.Confidence, &sig.Strike, &sig.Expiry,
		&sig.Premium, &sig.LotSize, &sig.StopLoss, &sig.Reason, &rawCtx, &sig.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(rawCtx, &sig.Context)
	return &sig, nil
}

// InsertOptionsTrade inserts a new trade row into options_trades.
func (s *Store) InsertOptionsTrade(ctx context.Context, trade OptionsTrade) (int, error) {
	if trade.Status == "" {
		trade.Status = "open"
	}
	if trade.LotSize <= 0 {
		trade.LotSize = clients.ResolveLotSize(ctx, trade.Symbol, "options_trades insert")
	}
	if trade.Lots <= 0 {
		trade.Lots = 1
	}
	if trade.EntryTime.IsZero() {
		trade.EntryTime = time.Now().UTC()
	}
	var sigID any
	if trade.SignalID > 0 {
		sigID = trade.SignalID
	}
	var id int
	err := s.Pool.QueryRow(
		ctx,
		`INSERT INTO options_trades
		 (signal_id, symbol, direction, strike, expiry, entry_premium, exit_premium, lot_size, lots, pnl, entry_time, status)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		 RETURNING id`,
		sigID, trade.Symbol, trade.Direction, trade.Strike, trade.Expiry.Format("2006-01-02"),
		trade.EntryPremium, trade.ExitPremium, trade.LotSize, trade.Lots, trade.PnL, trade.EntryTime, trade.Status,
	).Scan(&id)
	return id, err
}

// CloseOptionsTrade closes an open options_trades row with exit premium, pnl, and exit time.
func (s *Store) CloseOptionsTrade(ctx context.Context, tradeID int, exitPremium, pnl float64, exitTime time.Time) error {
	if exitTime.IsZero() {
		exitTime = time.Now().UTC()
	}
	_, err := s.Pool.Exec(
		ctx,
		`UPDATE options_trades
		 SET exit_premium = $1, pnl = $2, exit_time = $3, status = 'closed'
		 WHERE id = $4`,
		exitPremium, pnl, exitTime, tradeID,
	)
	return err
}

// GetOpenOptionsTrades returns open options trades (optionally filtered by symbol).
func (s *Store) GetOpenOptionsTrades(ctx context.Context, symbol string) ([]OptionsTrade, error) {
	query := `SELECT id, COALESCE(signal_id, 0), symbol, direction, strike, expiry,
	                 COALESCE(entry_premium, 0), COALESCE(exit_premium, 0), lot_size, lots, pnl,
	                 COALESCE(entry_time, created_at), COALESCE(exit_time, created_at), status, created_at
	          FROM options_trades WHERE status = 'open'`
	var args []any
	if symbol != "" {
		query += ` AND symbol = $1`
		args = append(args, symbol)
	}
	query += ` ORDER BY created_at DESC`
	return s.scanOptionsTrades(ctx, query, args...)
}

// GetOptionsTrades returns options trades for symbol since `since`.
func (s *Store) GetOptionsTrades(ctx context.Context, symbol string, since time.Time) ([]OptionsTrade, error) {
	query := `SELECT id, COALESCE(signal_id, 0), symbol, direction, strike, expiry,
	                 COALESCE(entry_premium, 0), COALESCE(exit_premium, 0), lot_size, lots, pnl,
	                 COALESCE(entry_time, created_at), COALESCE(exit_time, created_at), status, created_at
	          FROM options_trades WHERE created_at >= $1`
	args := []any{since}
	if symbol != "" {
		query += ` AND symbol = $2`
		args = append(args, symbol)
	}
	query += ` ORDER BY created_at DESC`
	return s.scanOptionsTrades(ctx, query, args...)
}

func (s *Store) scanOptionsTrades(ctx context.Context, query string, args ...any) ([]OptionsTrade, error) {
	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []OptionsTrade
	for rows.Next() {
		var t OptionsTrade
		if err := rows.Scan(
			&t.ID, &t.SignalID, &t.Symbol, &t.Direction, &t.Strike, &t.Expiry,
			&t.EntryPremium, &t.ExitPremium, &t.LotSize, &t.Lots, &t.PnL,
			&t.EntryTime, &t.ExitTime, &t.Status, &t.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpsertOptionsPerformance aggregates closed options_trades for symbol in [periodStart, periodEnd] and upserts options_performance.
func (s *Store) UpsertOptionsPerformance(ctx context.Context, symbol string, periodStart, periodEnd time.Time) error {
	var total, wins, losses int
	var totalPnL, avgPnL, maxWin, maxLoss float64
	err := s.Pool.QueryRow(
		ctx,
		`SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN pnl > 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN pnl <= 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(pnl), 0),
			COALESCE(AVG(pnl), 0),
			COALESCE(MAX(CASE WHEN pnl > 0 THEN pnl ELSE 0 END), 0),
			COALESCE(MIN(CASE WHEN pnl < 0 THEN pnl ELSE 0 END), 0)
		 FROM options_trades
		 WHERE symbol = $1 AND status = 'closed' AND entry_time BETWEEN $2 AND $3`,
		symbol, periodStart, periodEnd,
	).Scan(&total, &wins, &losses, &totalPnL, &avgPnL, &maxWin, &maxLoss)
	if err != nil {
		return err
	}

	winRate := 0.0
	if total > 0 {
		winRate = (float64(wins) / float64(total)) * 100.0
	}

	_, err = s.Pool.Exec(
		ctx,
		`INSERT INTO options_performance
		 (symbol, period_start, period_end, total_trades, wins, losses, total_pnl, avg_pnl, max_win, max_loss, win_rate, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, NOW())
		 ON CONFLICT (symbol, period_start, period_end) DO UPDATE SET
			total_trades = EXCLUDED.total_trades,
			wins = EXCLUDED.wins,
			losses = EXCLUDED.losses,
			total_pnl = EXCLUDED.total_pnl,
			avg_pnl = EXCLUDED.avg_pnl,
			max_win = EXCLUDED.max_win,
			max_loss = EXCLUDED.max_loss,
			win_rate = EXCLUDED.win_rate,
			updated_at = NOW()`,
		symbol, periodStart.Format("2006-01-02"), periodEnd.Format("2006-01-02"),
		total, wins, losses, totalPnL, avgPnL, maxWin, maxLoss, winRate,
	)
	return err
}

// GetOptionsPerformance returns the most recent options_performance row for symbol since `since`.
func (s *Store) GetOptionsPerformance(ctx context.Context, symbol string, since time.Time) (*OptionsPerformance, error) {
	var p OptionsPerformance
	err := s.Pool.QueryRow(
		ctx,
		`SELECT id, symbol, period_start, period_end, total_trades, wins, losses, total_pnl, avg_pnl, max_win, max_loss, win_rate, updated_at
		 FROM options_performance
		 WHERE symbol = $1 AND period_end >= $2
		 ORDER BY updated_at DESC LIMIT 1`,
		symbol, since.Format("2006-01-02"),
	).Scan(
		&p.ID, &p.Symbol, &p.PeriodStart, &p.PeriodEnd, &p.TotalTrades, &p.Wins, &p.Losses,
		&p.TotalPnL, &p.AvgPnL, &p.MaxWin, &p.MaxLoss, &p.WinRate, &p.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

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
			_ = json.Unmarshal(metaBytes, &p.Metadata)
		}
		if p.Metadata == nil {
			p.Metadata = map[string]interface{}{}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
