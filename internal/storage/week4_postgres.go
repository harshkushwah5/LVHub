package storage

import (
	"context"
	"encoding/json"
	"time"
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
		lotSize = 75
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
		trade.LotSize = 75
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
