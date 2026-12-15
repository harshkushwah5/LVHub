package storage

import (
	"context"
	"encoding/json"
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

// EventLogRow represents a row in events_log.
type EventLogRow struct {
	ID        int64          `json:"id"`
	EventType string         `json:"event_type"`
	Payload   map[string]any `json:"payload"`
	CreatedAt time.Time      `json:"created_at"`
}

// MTFAnalysis represents a row in multi_tf_analysis.
type MTFAnalysis struct {
	ID              int64          `json:"id"`
	Symbol          string         `json:"symbol"`
	TF1m            map[string]any `json:"tf_1m"`
	TF5m            map[string]any `json:"tf_5m"`
	TF15m           map[string]any `json:"tf_15m"`
	TFDaily         map[string]any `json:"tf_daily"`
	ConfluenceScore float64        `json:"confluence_score"`
	Direction       string         `json:"direction"`
	AnalyzedAt      time.Time      `json:"analyzed_at"`
}

// GreeksSnapshot represents a row in greeks_snapshots.
type GreeksSnapshot struct {
	ID         int64     `json:"id"`
	Symbol     string    `json:"symbol"`
	Strike     float64   `json:"strike"`
	OptionType string    `json:"option_type"`
	Expiry     time.Time `json:"expiry"`
	Spot       float64   `json:"spot"`
	Delta      float64   `json:"delta"`
	Gamma      float64   `json:"gamma"`
	Theta      float64   `json:"theta"`
	Vega       float64   `json:"vega"`
	ComputedAt time.Time `json:"computed_at"`
}

// CorrelationData represents a row in correlation_data.
type CorrelationData struct {
	ID          int64     `json:"id"`
	Pair        string    `json:"pair"`
	Correlation float64   `json:"correlation"`
	WindowDays  int       `json:"window_days"`
	ComputedAt  time.Time `json:"computed_at"`
}

// SessionProfile represents a row in session_profiles.
type SessionProfile struct {
	ID            int64     `json:"id"`
	SessionName   string    `json:"session_name"`
	AvgVolume     int64     `json:"avg_volume"`
	AvgVolatility float64   `json:"avg_volatility"`
	WinRate       float64   `json:"win_rate"`
	AvgMovePct    float64   `json:"avg_move_pct"`
	SampleDays    int       `json:"sample_days"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// RiskState represents a row in risk_state.
type RiskState struct {
	ID               int64     `json:"id"`
	Date             time.Time `json:"date"`
	StartingCapital  float64   `json:"starting_capital"`
	CurrentCapital   float64   `json:"current_capital"`
	PeakCapital      float64   `json:"peak_capital"`
	DrawdownPct      float64   `json:"drawdown_pct"`
	TradesCount      int       `json:"trades_count"`
	WinsCount        int       `json:"wins_count"`
	KillSwitchActive bool      `json:"kill_switch_active"`
	KillSwitchReason string    `json:"kill_switch_reason"`
	UpdatedAt        time.Time `json:"updated_at"`
}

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

// GetTicksInWindow returns ticks between from and to.
func (s *Store) GetTicksInWindow(ctx context.Context, symbol string, from, to time.Time) ([]PriceTick, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, symbol, ltp, volume, COALESCE(bid, 0), COALESCE(ask, 0), tick_time FROM price_ticks WHERE symbol = $1 AND tick_time >= $2 AND tick_time <= $3 ORDER BY tick_time ASC`, symbol, from, to)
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

// LogEvent persists an event to events_log.
func (s *Store) LogEvent(ctx context.Context, eventType string, payload map[string]any) error {
	raw, _ := json.Marshal(payload)
	_, err := s.Pool.Exec(ctx, `INSERT INTO events_log (event_type, payload) VALUES ($1, $2::jsonb)`, eventType, string(raw))
	return err
}

// GetRecentEventsLog returns recent events of eventType.
func (s *Store) GetRecentEventsLog(ctx context.Context, eventType string, limit int) ([]EventLogRow, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, event_type, payload, created_at FROM events_log WHERE event_type = $1 ORDER BY created_at DESC LIMIT $2`, eventType, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventLogRow
	for rows.Next() {
		var e EventLogRow
		var raw []byte
		if err := rows.Scan(&e.ID, &e.EventType, &raw, &e.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &e.Payload)
		out = append(out, e)
	}
	return out, rows.Err()
}

// InsertMTFAnalysis persists multi-timeframe confluence results.
func (s *Store) InsertMTFAnalysis(ctx context.Context, mtf MTFAnalysis) error {
	r1, _ := json.Marshal(mtf.TF1m)
	r5, _ := json.Marshal(mtf.TF5m)
	r15, _ := json.Marshal(mtf.TF15m)
	rd, _ := json.Marshal(mtf.TFDaily)
	_, err := s.Pool.Exec(ctx, `INSERT INTO multi_tf_analysis (symbol, tf_1m, tf_5m, tf_15m, tf_daily, confluence_score, direction) VALUES ($1, $2::jsonb, $3::jsonb, $4::jsonb, $5::jsonb, $6, $7)`, mtf.Symbol, string(r1), string(r5), string(r15), string(rd), mtf.ConfluenceScore, mtf.Direction)
	return err
}

// GetLatestMTF returns the most recent MTFAnalysis for symbol.
func (s *Store) GetLatestMTF(ctx context.Context, symbol string) (*MTFAnalysis, error) {
	var m MTFAnalysis
	var r1, r5, r15, rd []byte
	err := s.Pool.QueryRow(ctx, `SELECT id, symbol, tf_1m, tf_5m, tf_15m, tf_daily, confluence_score, direction, analyzed_at FROM multi_tf_analysis WHERE symbol = $1 ORDER BY analyzed_at DESC LIMIT 1`, symbol).
		Scan(&m.ID, &m.Symbol, &r1, &r5, &r15, &rd, &m.ConfluenceScore, &m.Direction, &m.AnalyzedAt)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(r1, &m.TF1m)
	_ = json.Unmarshal(r5, &m.TF5m)
	_ = json.Unmarshal(r15, &m.TF15m)
	_ = json.Unmarshal(rd, &m.TFDaily)
	return &m, nil
}

// InsertGreeks persists a Black-Scholes Greeks snapshot.
func (s *Store) InsertGreeks(ctx context.Context, g GreeksSnapshot) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO greeks_snapshots (symbol, strike, option_type, expiry, spot, delta, gamma, theta, vega) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, g.Symbol, g.Strike, g.OptionType, g.Expiry, g.Spot, g.Delta, g.Gamma, g.Theta, g.Vega)
	return err
}

// GetLatestGreeks returns recent Greeks snapshots for symbol and expiry.
func (s *Store) GetLatestGreeks(ctx context.Context, symbol string, expiry time.Time) ([]GreeksSnapshot, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, symbol, strike, option_type, expiry, spot, delta, gamma, theta, vega, computed_at FROM greeks_snapshots WHERE symbol = $1 AND expiry = $2 ORDER BY computed_at DESC LIMIT 50`, symbol, expiry)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GreeksSnapshot
	for rows.Next() {
		var g GreeksSnapshot
		if err := rows.Scan(&g.ID, &g.Symbol, &g.Strike, &g.OptionType, &g.Expiry, &g.Spot, &g.Delta, &g.Gamma, &g.Theta, &g.Vega, &g.ComputedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// UpsertCorrelation inserts a rolling correlation record.
func (s *Store) UpsertCorrelation(ctx context.Context, pair string, corr float64, windowDays int) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO correlation_data (pair, correlation, window_days) VALUES ($1, $2, $3)`, pair, corr, windowDays)
	return err
}

// GetCorrelations returns the latest correlation per pair.
func (s *Store) GetCorrelations(ctx context.Context) ([]CorrelationData, error) {
	rows, err := s.Pool.Query(ctx, `SELECT DISTINCT ON (pair) id, pair, correlation, window_days, computed_at FROM correlation_data ORDER BY pair, computed_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CorrelationData
	for rows.Next() {
		var c CorrelationData
		if err := rows.Scan(&c.ID, &c.Pair, &c.Correlation, &c.WindowDays, &c.ComputedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpsertSessionProfile inserts or updates an intraday session profile.
func (s *Store) UpsertSessionProfile(ctx context.Context, sessionName string, p SessionProfile) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO session_profiles (session_name, avg_volume, avg_volatility, win_rate, avg_move_pct, sample_days, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, NOW())
		 ON CONFLICT (session_name) DO UPDATE SET
			avg_volume = EXCLUDED.avg_volume,
			avg_volatility = EXCLUDED.avg_volatility,
			win_rate = EXCLUDED.win_rate,
			avg_move_pct = EXCLUDED.avg_move_pct,
			sample_days = EXCLUDED.sample_days,
			updated_at = NOW()`,
		sessionName, p.AvgVolume, p.AvgVolatility, p.WinRate, p.AvgMovePct, p.SampleDays,
	)
	return err
}

// GetSessionProfile returns the profile for sessionName.
func (s *Store) GetSessionProfile(ctx context.Context, sessionName string) (*SessionProfile, error) {
	var p SessionProfile
	err := s.Pool.QueryRow(ctx, `SELECT id, session_name, COALESCE(avg_volume,0), COALESCE(avg_volatility,0), COALESCE(win_rate,0), COALESCE(avg_move_pct,0), sample_days, updated_at FROM session_profiles WHERE session_name = $1`, sessionName).
		Scan(&p.ID, &p.SessionName, &p.AvgVolume, &p.AvgVolatility, &p.WinRate, &p.AvgMovePct, &p.SampleDays, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// GetAllSessionProfiles returns all intraday session profiles.
func (s *Store) GetAllSessionProfiles(ctx context.Context) ([]SessionProfile, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, session_name, COALESCE(avg_volume,0), COALESCE(avg_volatility,0), COALESCE(win_rate,0), COALESCE(avg_move_pct,0), sample_days, updated_at FROM session_profiles ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionProfile
	for rows.Next() {
		var p SessionProfile
		if err := rows.Scan(&p.ID, &p.SessionName, &p.AvgVolume, &p.AvgVolatility, &p.WinRate, &p.AvgMovePct, &p.SampleDays, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpsertRiskState inserts or updates today's risk_state row.
func (s *Store) UpsertRiskState(ctx context.Context, date time.Time, state RiskState) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO risk_state (date, starting_capital, current_capital, peak_capital, drawdown_pct, trades_count, wins_count, kill_switch_active, kill_switch_reason, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOW())
		 ON CONFLICT (date) DO UPDATE SET
			current_capital = EXCLUDED.current_capital,
			peak_capital = EXCLUDED.peak_capital,
			drawdown_pct = EXCLUDED.drawdown_pct,
			trades_count = EXCLUDED.trades_count,
			wins_count = EXCLUDED.wins_count,
			kill_switch_active = EXCLUDED.kill_switch_active,
			kill_switch_reason = EXCLUDED.kill_switch_reason,
			updated_at = NOW()`,
		date.Format("2006-01-02"), state.StartingCapital, state.CurrentCapital, state.PeakCapital,
		state.DrawdownPct, state.TradesCount, state.WinsCount, state.KillSwitchActive, state.KillSwitchReason,
	)
	return err
}

// GetRiskState fetches risk_state for the given date.
func (s *Store) GetRiskState(ctx context.Context, date time.Time) (*RiskState, error) {
	var r RiskState
	err := s.Pool.QueryRow(ctx, `SELECT id, date, starting_capital, current_capital, peak_capital, drawdown_pct, trades_count, wins_count, kill_switch_active, COALESCE(kill_switch_reason,''), updated_at FROM risk_state WHERE date = $1`, date.Format("2006-01-02")).
		Scan(&r.ID, &r.Date, &r.StartingCapital, &r.CurrentCapital, &r.PeakCapital, &r.DrawdownPct, &r.TradesCount, &r.WinsCount, &r.KillSwitchActive, &r.KillSwitchReason, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ActivateKillSwitch marks kill_switch_active=TRUE for date.
func (s *Store) ActivateKillSwitch(ctx context.Context, date time.Time, reason string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE risk_state SET kill_switch_active = TRUE, kill_switch_reason = $1, updated_at = NOW() WHERE date = $2`, reason, date.Format("2006-01-02"))
	return err
}

// InsertDailyReport inserts or updates a daily_reports row.
func (s *Store) InsertDailyReport(ctx context.Context, date time.Time, summary map[string]any, trades []any, pnl float64) error {
	sRaw, _ := json.Marshal(summary)
	tRaw, _ := json.Marshal(trades)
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
	sRaw, _ := json.Marshal(summary)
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
	_ = json.Unmarshal(sRaw, &dr.Summary)
	_ = json.Unmarshal(tRaw, &dr.TradesData)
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
		_ = json.Unmarshal(sRaw, &w.Summary)
		out = append(out, w)
	}
	return out, rows.Err()
}
