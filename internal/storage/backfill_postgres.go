package storage

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/harshkushwah5/LVHub/internal/clients"
)

// CreateBackfillJob inserts a pending backfill job and returns its ID.
func (s *Store) CreateBackfillJob(ctx context.Context, jobType, symbol, timeframe string, from, to time.Time) (int, error) {
	var id int
	err := s.Pool.QueryRow(
		ctx,
		`INSERT INTO backfill_jobs (job_type, symbol, timeframe, period_start, period_end, status)
		 VALUES ($1, $2, $3, $4, $5, 'pending')
		 RETURNING id`,
		jobType, symbol, timeframe, from.Format("2006-01-02"), to.Format("2006-01-02"),
	).Scan(&id)
	return id, err
}

// GetPendingBackfillJobs returns pending or partial jobs ordered by created_at ASC.
func (s *Store) GetPendingBackfillJobs(ctx context.Context) ([]BackfillJob, error) {
	return s.ListBackfillJobs(ctx, "pending")
}

// ListBackfillJobs returns backfill jobs filtered by status ("all" returns all).
func (s *Store) ListBackfillJobs(ctx context.Context, status string) ([]BackfillJob, error) {
	var rows pgx.Rows
	var err error
	if status == "" || status == "all" {
		rows, err = s.Pool.Query(ctx,
			`SELECT id, job_type, COALESCE(symbol,''), COALESCE(timeframe,''), period_start, period_end, status,
			        rows_fetched, rows_stored, last_checkpoint, COALESCE(error_message,''), started_at, completed_at, created_at
			 FROM backfill_jobs ORDER BY created_at DESC LIMIT 100`)
	} else {
		rows, err = s.Pool.Query(ctx,
			`SELECT id, job_type, COALESCE(symbol,''), COALESCE(timeframe,''), period_start, period_end, status,
			        rows_fetched, rows_stored, last_checkpoint, COALESCE(error_message,''), started_at, completed_at, created_at
			 FROM backfill_jobs WHERE status = $1 ORDER BY created_at ASC LIMIT 100`, status)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BackfillJob
	for rows.Next() {
		var j BackfillJob
		if err := rows.Scan(&j.ID, &j.JobType, &j.Symbol, &j.Timeframe, &j.PeriodStart, &j.PeriodEnd, &j.Status,
			&j.RowsFetched, &j.RowsStored, &j.LastCheckpoint, &j.ErrorMessage, &j.StartedAt, &j.CompletedAt, &j.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// GetBackfillJob returns a single job by ID.
func (s *Store) GetBackfillJob(ctx context.Context, id int) (*BackfillJob, error) {
	var j BackfillJob
	err := s.Pool.QueryRow(ctx,
		`SELECT id, job_type, COALESCE(symbol,''), COALESCE(timeframe,''), period_start, period_end, status,
		        rows_fetched, rows_stored, last_checkpoint, COALESCE(error_message,''), started_at, completed_at, created_at
		 FROM backfill_jobs WHERE id = $1`, id,
	).Scan(&j.ID, &j.JobType, &j.Symbol, &j.Timeframe, &j.PeriodStart, &j.PeriodEnd, &j.Status,
		&j.RowsFetched, &j.RowsStored, &j.LastCheckpoint, &j.ErrorMessage, &j.StartedAt, &j.CompletedAt, &j.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// MarkJobRunning marks jobID as running.
func (s *Store) MarkJobRunning(ctx context.Context, jobID int) error {
	_, err := s.Pool.Exec(ctx, `UPDATE backfill_jobs SET status = 'running', started_at = NOW(), error_message = '' WHERE id = $1`, jobID)
	return err
}

// UpdateJobProgress saves checkpoint and row counts for jobID.
func (s *Store) UpdateJobProgress(ctx context.Context, jobID int, checkpoint time.Time, fetched, stored int) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE backfill_jobs SET last_checkpoint = $1, rows_fetched = $2, rows_stored = $3 WHERE id = $4`,
		checkpoint.Format("2006-01-02"), fetched, stored, jobID)
	return err
}

// MarkJobCompleted marks jobID as completed.
func (s *Store) MarkJobCompleted(ctx context.Context, jobID int, checkpoint time.Time, fetched, stored int) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE backfill_jobs SET status = 'completed', last_checkpoint = $1, rows_fetched = $2, rows_stored = $3, completed_at = NOW() WHERE id = $4`,
		checkpoint.Format("2006-01-02"), fetched, stored, jobID)
	return err
}

// MarkJobFailed marks jobID as failed with error message and checkpoint.
func (s *Store) MarkJobFailed(ctx context.Context, jobID int, errMsg string, checkpoint time.Time, fetched, stored int) error {
	var cp *string
	if !checkpoint.IsZero() {
		s := checkpoint.Format("2006-01-02")
		cp = &s
	}
	_, err := s.Pool.Exec(ctx,
		`UPDATE backfill_jobs SET status = 'failed', error_message = $1, last_checkpoint = COALESCE($2::date, last_checkpoint), rows_fetched = $3, rows_stored = $4 WHERE id = $5`,
		errMsg, cp, fetched, stored, jobID)
	return err
}

// RetryBackfillJob resets a failed/partial job to pending.
func (s *Store) RetryBackfillJob(ctx context.Context, jobID int) error {
	_, err := s.Pool.Exec(ctx, `UPDATE backfill_jobs SET status = 'pending', error_message = '' WHERE id = $1`, jobID)
	return err
}

// BulkInsertHistoricalCandles inserts candles via pgx.CopyFrom into a temp table then ON CONFLICT DO NOTHING.
func (s *Store) BulkInsertHistoricalCandles(ctx context.Context, symbol, timeframe string, candles []clients.Candle) (int, error) {
	if len(candles) == 0 {
		return 0, nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) // Rollback after Commit is a no-op

	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE tmp_hcandles (LIKE historical_candles INCLUDING DEFAULTS) ON COMMIT DROP`); err != nil {
		return 0, err
	}
	rows := make([][]any, 0, len(candles))
	for _, c := range candles {
		rows = append(rows, []any{symbol, timeframe, c.Timestamp, c.Open, c.High, c.Low, c.Close, c.Volume})
	}
	_, err = tx.CopyFrom(
		ctx,
		pgx.Identifier{"tmp_hcandles"},
		[]string{"symbol", "timeframe", "bar_time", "open", "high", "low", "close", "volume"},
		pgx.CopyFromRows(rows),
	)
	if err != nil {
		return 0, err
	}
	tag, err := tx.Exec(ctx,
		`INSERT INTO historical_candles (symbol, timeframe, bar_time, open, high, low, close, volume)
		 SELECT symbol, timeframe, bar_time, open, high, low, close, volume FROM tmp_hcandles
		 ON CONFLICT (symbol, timeframe, bar_time) DO NOTHING`)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// BulkInsertHistoricalOptionEOD inserts EOD option rows via pgx.CopyFrom + ON CONFLICT DO NOTHING.
func (s *Store) BulkInsertHistoricalOptionEOD(ctx context.Context, optRows []HistoricalOptionEOD) (int, error) {
	if len(optRows) == 0 {
		return 0, nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) // Rollback after Commit is a no-op

	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE tmp_hopt (LIKE historical_option_eod INCLUDING DEFAULTS) ON COMMIT DROP`); err != nil {
		return 0, err
	}
	rows := make([][]any, 0, len(optRows))
	for _, r := range optRows {
		rows = append(rows, []any{
			r.TradeDate.Format("2006-01-02"), r.Symbol, r.Expiry.Format("2006-01-02"),
			r.Strike, r.OptionType, r.Open, r.High, r.Low, r.Close, r.SettlePrice,
			r.Volume, r.OI, r.ChangeOI, r.ImpliedVol,
		})
	}
	_, err = tx.CopyFrom(
		ctx,
		pgx.Identifier{"tmp_hopt"},
		[]string{"trade_date", "symbol", "expiry", "strike", "option_type", "open", "high", "low", "close", "settle_price", "volume", "oi", "change_oi", "implied_vol"},
		pgx.CopyFromRows(rows),
	)
	if err != nil {
		return 0, err
	}
	tag, err := tx.Exec(ctx,
		`INSERT INTO historical_option_eod (trade_date, symbol, expiry, strike, option_type, open, high, low, close, settle_price, volume, oi, change_oi, implied_vol)
		 SELECT trade_date, symbol, expiry, strike, option_type, open, high, low, close, settle_price, volume, oi, change_oi, implied_vol FROM tmp_hopt
		 ON CONFLICT (trade_date, symbol, expiry, strike, option_type) DO NOTHING`)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// GetOptionsNeedingIV returns up to limit EOD option rows where implied_vol IS NULL.
func (s *Store) GetOptionsNeedingIV(ctx context.Context, limit int) ([]HistoricalOptionEOD, error) {
	if limit <= 0 {
		limit = 1000
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT id, trade_date, symbol, expiry, strike, option_type, open, high, low, close, settle_price, volume, oi, change_oi
		 FROM historical_option_eod WHERE implied_vol IS NULL LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoricalOptionEOD
	for rows.Next() {
		var r HistoricalOptionEOD
		if err := rows.Scan(&r.ID, &r.TradeDate, &r.Symbol, &r.Expiry, &r.Strike, &r.OptionType,
			&r.Open, &r.High, &r.Low, &r.Close, &r.SettlePrice, &r.Volume, &r.OI, &r.ChangeOI); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateOptionIV sets implied_vol on a historical_option_eod row.
func (s *Store) UpdateOptionIV(ctx context.Context, rowID int64, iv float64) error {
	_, err := s.Pool.Exec(ctx, `UPDATE historical_option_eod SET implied_vol = $1 WHERE id = $2`, iv, rowID)
	return err
}

// GetHistoricalSpotClose returns the daily close for symbol on date from historical_candles.
func (s *Store) GetHistoricalSpotClose(ctx context.Context, symbol string, date time.Time) (float64, error) {
	var closePx float64
	err := s.Pool.QueryRow(ctx,
		`SELECT close FROM historical_candles
		 WHERE symbol = $1 AND timeframe = 'ONE_DAY' AND bar_time::date = $2::date
		 ORDER BY bar_time DESC LIMIT 1`,
		symbol, date.Format("2006-01-02"),
	).Scan(&closePx)
	return closePx, err
}

// GetHistoricalCandles returns stored historical candles for symbol/timeframe in [from, to].
func (s *Store) GetHistoricalCandles(ctx context.Context, symbol, timeframe string, from, to time.Time) ([]HistoricalCandle, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT id, symbol, timeframe, bar_time, open, high, low, close, volume
		 FROM historical_candles
		 WHERE symbol = $1 AND timeframe = $2 AND bar_time >= $3 AND bar_time <= $4
		 ORDER BY bar_time ASC`,
		symbol, timeframe, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoricalCandle
	for rows.Next() {
		var c HistoricalCandle
		if err := rows.Scan(&c.ID, &c.Symbol, &c.Timeframe, &c.BarTime, &c.Open, &c.High, &c.Low, &c.Close, &c.Volume); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetHistoricalOptionEOD returns stored EOD options filtered by symbol and optional expiry/trade_date.
func (s *Store) GetHistoricalOptionEOD(ctx context.Context, symbol string, expiry, tradeDate *time.Time) ([]HistoricalOptionEOD, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT id, trade_date, symbol, expiry, strike, option_type, open, high, low, close, settle_price, volume, oi, change_oi, implied_vol
		 FROM historical_option_eod
		 WHERE symbol = $1
		   AND ($2::date IS NULL OR expiry = $2::date)
		   AND ($3::date IS NULL OR trade_date = $3::date)
		 ORDER BY trade_date DESC, strike ASC LIMIT 500`,
		symbol, expiry, tradeDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoricalOptionEOD
	for rows.Next() {
		var r HistoricalOptionEOD
		if err := rows.Scan(&r.ID, &r.TradeDate, &r.Symbol, &r.Expiry, &r.Strike, &r.OptionType,
			&r.Open, &r.High, &r.Low, &r.Close, &r.SettlePrice, &r.Volume, &r.OI, &r.ChangeOI, &r.ImpliedVol); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetHistoricalIVSeries returns daily average implied_vol for symbol over the last `limit` days.
func (s *Store) GetHistoricalIVSeries(ctx context.Context, symbol string, limit int) ([]float64, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT AVG(implied_vol) * 100.0
		 FROM historical_option_eod
		 WHERE symbol = $1 AND implied_vol IS NOT NULL
		 GROUP BY trade_date
		 ORDER BY trade_date DESC LIMIT $2`, symbol, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []float64
	for rows.Next() {
		var v float64
		if err := rows.Scan(&v); err == nil {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

// InsertHistoricalVIX upserts a daily VIX bar.
func (s *Store) InsertHistoricalVIX(ctx context.Context, date time.Time, open, high, low, close float64) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO historical_vix (trade_date, open, high, low, close) VALUES ($1,$2,$3,$4,$5)
		 ON CONFLICT (trade_date) DO NOTHING`,
		date.Format("2006-01-02"), open, high, low, close)
	return err
}

// GetHistoricalVIX returns VIX bars in [from, to].
func (s *Store) GetHistoricalVIX(ctx context.Context, from, to time.Time) ([]HistoricalVIX, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT trade_date, open, high, low, close FROM historical_vix
		 WHERE trade_date >= $1::date AND trade_date <= $2::date ORDER BY trade_date ASC`,
		from.Format("2006-01-02"), to.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoricalVIX
	for rows.Next() {
		var v HistoricalVIX
		if err := rows.Scan(&v.TradeDate, &v.Open, &v.High, &v.Low, &v.Close); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// InsertHistoricalSectorEOD upserts a daily sector index bar.
func (s *Store) InsertHistoricalSectorEOD(ctx context.Context, date time.Time, sectorName string, rec SectorRec) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO historical_sector_eod (trade_date, sector_name, open, high, low, close, change_pct, volume)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		 ON CONFLICT (trade_date, sector_name) DO NOTHING`,
		date.Format("2006-01-02"), sectorName, rec.Open, rec.High, rec.Low, rec.Close, rec.ChangePct, rec.Volume)
	return err
}

// BulkInsertHistoricalCandlesWithSource inserts candles tagged with source ("lvtrade" / "lvtrade_shadow" / "angel").
func (s *Store) BulkInsertHistoricalCandlesWithSource(ctx context.Context, candles []HistoricalCandle, source string) (int, error) {
	if len(candles) == 0 {
		return 0, nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) // Rollback after Commit is a no-op

	_, err = tx.Exec(ctx, `CREATE TEMP TABLE _staging_candles (
		symbol VARCHAR(20), timeframe VARCHAR(20), bar_time TIMESTAMPTZ,
		open REAL, high REAL, low REAL, close REAL, volume BIGINT, source VARCHAR(30)
	) ON COMMIT DROP`)
	if err != nil {
		return 0, err
	}

	rows := make([][]any, len(candles))
	for i, c := range candles {
		rows[i] = []any{c.Symbol, c.Timeframe, c.BarTime, c.Open, c.High, c.Low, c.Close, c.Volume, source}
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"_staging_candles"},
		[]string{"symbol", "timeframe", "bar_time", "open", "high", "low", "close", "volume", "source"},
		pgx.CopyFromRows(rows),
	)
	if err != nil {
		return 0, err
	}

	res, err := tx.Exec(ctx, `
		INSERT INTO historical_candles (symbol, timeframe, bar_time, open, high, low, close, volume, source)
		SELECT symbol, timeframe, bar_time, open, high, low, close, volume, source FROM _staging_candles
		ON CONFLICT (symbol, timeframe, bar_time) DO NOTHING
	`)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return int(res.RowsAffected()), nil
}

// UpsertFIIDII inserts or updates an FII/DII daily flow row.
func (s *Store) UpsertFIIDII(ctx context.Context, date time.Time, category string, buy, sell, net float64, fetchedAt *time.Time) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `
		INSERT INTO historical_fii_dii (trade_date, category, buy_value, sell_value, net_value, fetched_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (trade_date, category) DO UPDATE SET
			buy_value = EXCLUDED.buy_value,
			sell_value = EXCLUDED.sell_value,
			net_value = EXCLUDED.net_value,
			fetched_at = COALESCE(EXCLUDED.fetched_at, historical_fii_dii.fetched_at)
	`, date.Format("2006-01-02"), category, buy, sell, net, fetchedAt)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// RecordLVTradeImport logs an import attempt in lvtrade_imports for audit.
func (s *Store) RecordLVTradeImport(ctx context.Context, importType, sourcePath string, rowsRead, rowsInserted, rowsSkipped int, status, errMsg string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO lvtrade_imports (import_type, source_path, rows_read, rows_inserted, rows_skipped, status, error_message)
		VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''))
	`, importType, sourcePath, rowsRead, rowsInserted, rowsSkipped, status, errMsg)
	return err
}

// GetRecentLVTradeImports returns recent rows from lvtrade_imports.
func (s *Store) GetRecentLVTradeImports(ctx context.Context, limit int) ([]LVTradeImportRecord, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, import_type, source_path, rows_read, rows_inserted, rows_skipped, status, COALESCE(error_message,''), imported_at
		FROM lvtrade_imports ORDER BY imported_at DESC LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LVTradeImportRecord
	for rows.Next() {
		var r LVTradeImportRecord
		if err := rows.Scan(&r.ID, &r.ImportType, &r.SourcePath, &r.RowsRead, &r.RowsInserted, &r.RowsSkipped, &r.Status, &r.ErrorMessage, &r.ImportedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
