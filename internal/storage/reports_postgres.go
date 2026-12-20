package storage

import (
	"context"
	"encoding/json"
	"time"
)

// DailyReport represents a row in daily_reports.
type DailyReport struct {
	ID          int64          `json:"id"`
	ReportDate  time.Time      `json:"report_date"`
	Summary     map[string]any `json:"summary"`
	TradesData  []any          `json:"trades_data"`
	PnL         float64        `json:"pnl"`
	GeneratedAt time.Time      `json:"generated_at"`
}

// WeeklyReport represents a row in weekly_reports.
type WeeklyReport struct {
	ID            int64          `json:"id"`
	WeekStart     time.Time      `json:"week_start"`
	WeekEnd       time.Time      `json:"week_end"`
	Summary       map[string]any `json:"summary"`
	PnL           float64        `json:"pnl"`
	BestStrategy  string         `json:"best_strategy"`
	WorstStrategy string         `json:"worst_strategy"`
	GeneratedAt   time.Time      `json:"generated_at"`
}

// InsertDailyReport inserts or updates a daily_reports row.
func (s *Store) InsertDailyReport(ctx context.Context, date time.Time, summary map[string]any, trades []any, pnl float64) error {
	sRaw, _ := json.Marshal(summary) // plain data: Marshal cannot fail
	tRaw, _ := json.Marshal(trades)  // plain data: Marshal cannot fail
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO daily_reports (report_date, summary, trades_data, pnl)
		 VALUES ($1, $2::jsonb, $3::jsonb, $4)
		 ON CONFLICT (report_date) DO UPDATE SET summary = EXCLUDED.summary, trades_data = EXCLUDED.trades_data, pnl = EXCLUDED.pnl, generated_at = NOW()`,
		date.Format("2006-01-02"), string(sRaw), string(tRaw), pnl,
	)
	return err
}

// InsertWeeklyReport stores a weekly_reports row.
func (s *Store) InsertWeeklyReport(ctx context.Context, weekStart, weekEnd time.Time, summary map[string]any, pnl float64, bestStrat, worstStrat string) error {
	sRaw, _ := json.Marshal(summary) // plain data: Marshal cannot fail
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO weekly_reports (week_start, week_end, summary, pnl, best_strategy, worst_strategy)
		 VALUES ($1, $2, $3::jsonb, $4, $5, $6)`,
		weekStart.Format("2006-01-02"), weekEnd.Format("2006-01-02"), string(sRaw), pnl, bestStrat, worstStrat,
	)
	return err
}

// GetDailyReport returns the daily report for date.
func (s *Store) GetDailyReport(ctx context.Context, date time.Time) (*DailyReport, error) {
	var dr DailyReport
	var sRaw, tRaw []byte
	err := s.Pool.QueryRow(ctx, `SELECT id, report_date, summary, trades_data, pnl, generated_at FROM daily_reports WHERE report_date = $1`, date.Format("2006-01-02")).
		Scan(&dr.ID, &dr.ReportDate, &sRaw, &tRaw, &dr.PnL, &dr.GeneratedAt)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(sRaw, &dr.Summary)    // a JSON column this service wrote; a bad value leaves the field empty
	_ = json.Unmarshal(tRaw, &dr.TradesData) // a JSON column this service wrote; a bad value leaves the field empty
	return &dr, nil
}

// GetWeeklyReports returns recent weekly reports.
func (s *Store) GetWeeklyReports(ctx context.Context, limit int) ([]WeeklyReport, error) {
	if limit <= 0 {
		limit = 4
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, week_start, week_end, summary, pnl, COALESCE(best_strategy,''), COALESCE(worst_strategy,''), generated_at FROM weekly_reports ORDER BY generated_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WeeklyReport
	for rows.Next() {
		var w WeeklyReport
		var sRaw []byte
		if err := rows.Scan(&w.ID, &w.WeekStart, &w.WeekEnd, &sRaw, &w.PnL, &w.BestStrategy, &w.WorstStrategy, &w.GeneratedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(sRaw, &w.Summary) // a JSON column this service wrote; a bad value leaves the field empty
		out = append(out, w)
	}
	return out, rows.Err()
}
