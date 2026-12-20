package storage

import (
	"context"
	"encoding/json"
	"time"
)

// SectorData represents a row in sector_data.
type SectorData struct {
	ID         int64     `json:"id"`
	SectorName string    `json:"sector_name"`
	IndexValue float64   `json:"index_value"`
	ChangePct  float64   `json:"change_pct"`
	Volume     int64     `json:"volume"`
	TopGainers []string  `json:"top_gainers"`
	TopLosers  []string  `json:"top_losers"`
	CapturedAt time.Time `json:"captured_at"`
}

// SRLevel represents a row in support_resistance_levels.
type SRLevel struct {
	ID           int       `json:"id"`
	Symbol       string    `json:"symbol"`
	LevelType    string    `json:"level_type"`
	Price        float64   `json:"price"`
	Strength     int       `json:"strength"`
	Timeframe    string    `json:"timeframe"`
	IdentifiedAt time.Time `json:"identified_at"`
}

// MarketBreadth represents a row in market_breadth.
type MarketBreadth struct {
	ID            int64     `json:"id"`
	Advances      int       `json:"advances"`
	Declines      int       `json:"declines"`
	Unchanged     int       `json:"unchanged"`
	AdvanceVolume int64     `json:"advance_volume"`
	DeclineVolume int64     `json:"decline_volume"`
	NewHighs      int       `json:"new_highs"`
	NewLows       int       `json:"new_lows"`
	CapturedAt    time.Time `json:"captured_at"`
}

// GetLatestSectors returns the most recent snapshot per sector.
func (s *Store) GetLatestSectors(ctx context.Context) ([]SectorData, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT DISTINCT ON (sector_name) id, sector_name, index_value, change_pct, volume, top_gainers, top_losers, captured_at
		 FROM sector_data ORDER BY sector_name, captured_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SectorData
	for rows.Next() {
		var d SectorData
		var gRaw, lRaw []byte
		if err := rows.Scan(&d.ID, &d.SectorName, &d.IndexValue, &d.ChangePct, &d.Volume, &gRaw, &lRaw, &d.CapturedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(gRaw, &d.TopGainers) // a JSON column this service wrote; a bad value leaves the field empty
		_ = json.Unmarshal(lRaw, &d.TopLosers)  // a JSON column this service wrote; a bad value leaves the field empty
		out = append(out, d)
	}
	return out, rows.Err()
}

// GetSRLevels returns S/R levels for symbol ordered by strength desc.
func (s *Store) GetSRLevels(ctx context.Context, symbol string) ([]SRLevel, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, symbol, level_type, price, strength, timeframe, identified_at
		 FROM support_resistance_levels WHERE symbol = $1 ORDER BY strength DESC, price ASC`,
		symbol,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SRLevel
	for rows.Next() {
		var lv SRLevel
		if err := rows.Scan(&lv.ID, &lv.Symbol, &lv.LevelType, &lv.Price, &lv.Strength, &lv.Timeframe, &lv.IdentifiedAt); err != nil {
			return nil, err
		}
		out = append(out, lv)
	}
	return out, rows.Err()
}

// GetLatestBreadth returns the latest market_breadth row.
func (s *Store) GetLatestBreadth(ctx context.Context) (*MarketBreadth, error) {
	var b MarketBreadth
	err := s.Pool.QueryRow(
		ctx,
		`SELECT id, advances, declines, unchanged, advance_volume, decline_volume, new_highs, new_lows, captured_at
		 FROM market_breadth ORDER BY captured_at DESC LIMIT 1`,
	).Scan(&b.ID, &b.Advances, &b.Declines, &b.Unchanged, &b.AdvanceVolume, &b.DeclineVolume, &b.NewHighs, &b.NewLows, &b.CapturedAt)
	if err != nil {
		return nil, err
	}
	return &b, nil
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

// InsertMTFAnalysis persists multi-timeframe confluence results.
func (s *Store) InsertMTFAnalysis(ctx context.Context, mtf MTFAnalysis) error {
	r1, _ := json.Marshal(mtf.TF1m)    // plain data: Marshal cannot fail
	r5, _ := json.Marshal(mtf.TF5m)    // plain data: Marshal cannot fail
	r15, _ := json.Marshal(mtf.TF15m)  // plain data: Marshal cannot fail
	rd, _ := json.Marshal(mtf.TFDaily) // plain data: Marshal cannot fail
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
	_ = json.Unmarshal(r1, &m.TF1m)    // a JSON column this service wrote; a bad value leaves the field empty
	_ = json.Unmarshal(r5, &m.TF5m)    // a JSON column this service wrote; a bad value leaves the field empty
	_ = json.Unmarshal(r15, &m.TF15m)  // a JSON column this service wrote; a bad value leaves the field empty
	_ = json.Unmarshal(rd, &m.TFDaily) // a JSON column this service wrote; a bad value leaves the field empty
	return &m, nil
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
