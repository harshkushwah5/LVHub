package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// PatternObservation represents a row in pattern_observations.
type PatternObservation struct {
	ID          int64          `json:"id"`
	PatternType string         `json:"pattern_type"`
	Conditions  map[string]any `json:"conditions"`
	Outcome     string         `json:"outcome"`
	PnL         float64        `json:"pnl"`
	ObservedAt  time.Time      `json:"observed_at"`
}

// PatternStats aggregates win rate, average PnL, and sample count for a pattern type.
type PatternStats struct {
	PatternType string  `json:"pattern_type"`
	WinRate     float64 `json:"win_rate"`
	AvgPnL      float64 `json:"avg_pnl"`
	SampleCount int     `json:"sample_count"`
}

// ParamConfig represents a row in param_configs.
type ParamConfig struct {
	ID           int            `json:"id"`
	StrategyName string         `json:"strategy_name"`
	Params       map[string]any `json:"params"`
	WinRate      float64        `json:"win_rate"`
	AvgPnL       float64        `json:"avg_pnl"`
	SampleCount  int            `json:"sample_count"`
	IsActive     bool           `json:"is_active"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
}

// ABTest represents a row in ab_tests.
type ABTest struct {
	ID        int            `json:"id"`
	TestName  string         `json:"test_name"`
	VariantA  map[string]any `json:"variant_a"`
	VariantB  map[string]any `json:"variant_b"`
	AWins     int            `json:"a_wins"`
	BWins     int            `json:"b_wins"`
	ATotalPnL float64        `json:"a_total_pnl"`
	BTotalPnL float64        `json:"b_total_pnl"`
	Status    string         `json:"status"`
	StartedAt time.Time      `json:"started_at"`
	EndedAt   *time.Time     `json:"ended_at,omitempty"`
}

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

// NewsEvent represents a row in news_events.
type NewsEvent struct {
	ID              int64     `json:"id"`
	EventType       string    `json:"event_type"`
	Headline        string    `json:"headline"`
	ImpactScore     float64   `json:"impact_score"`
	AffectedSymbols []string  `json:"affected_symbols"`
	Source          string    `json:"source"`
	SourceWeight    float64   `json:"source_weight"`
	PublishedAt     time.Time `json:"published_at"`
	CapturedAt      time.Time `json:"captured_at"`
}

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

// InsertPatternObservation records a trade pattern observation.
func (s *Store) InsertPatternObservation(ctx context.Context, patternType string, conditions map[string]any, outcome string, pnl float64) error {
	raw, err := json.Marshal(conditions)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(
		ctx,
		`INSERT INTO pattern_observations (pattern_type, conditions, outcome, pnl) VALUES ($1, $2::jsonb, $3, $4)`,
		patternType, string(raw), outcome, pnl,
	)
	return err
}

// GetPatternStats aggregates win_rate, avg_pnl, and sample_count for patternType.
func (s *Store) GetPatternStats(ctx context.Context, patternType string) (*PatternStats, error) {
	var st PatternStats
	st.PatternType = patternType
	err := s.Pool.QueryRow(
		ctx,
		`SELECT
			COALESCE(AVG(CASE WHEN outcome = 'win' THEN 100.0 ELSE 0.0 END), 0),
			COALESCE(AVG(pnl), 0),
			COUNT(*)
		 FROM pattern_observations WHERE pattern_type = $1`,
		patternType,
	).Scan(&st.WinRate, &st.AvgPnL, &st.SampleCount)
	if err != nil {
		return nil, err
	}
	return &st, nil
}

// QueryPatterns finds pattern observations matching conditions using JSONB @>.
func (s *Store) QueryPatterns(ctx context.Context, conditions map[string]any) ([]PatternObservation, error) {
	raw, err := json.Marshal(conditions)
	if err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, pattern_type, conditions, outcome, pnl, observed_at
		 FROM pattern_observations WHERE conditions @> $1::jsonb ORDER BY observed_at DESC`,
		string(raw),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PatternObservation
	for rows.Next() {
		var p PatternObservation
		var condBytes []byte
		if err := rows.Scan(&p.ID, &p.PatternType, &condBytes, &p.Outcome, &p.PnL, &p.ObservedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(condBytes, &p.Conditions)
		out = append(out, p)
	}
	return out, rows.Err()
}

// InsertParamConfig registers a strategy parameter variant.
func (s *Store) InsertParamConfig(ctx context.Context, strategyName string, params map[string]any) (int, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return 0, err
	}
	var id int
	err = s.Pool.QueryRow(
		ctx,
		`INSERT INTO param_configs (strategy_name, params) VALUES ($1, $2::jsonb) RETURNING id`,
		strategyName, string(raw),
	).Scan(&id)
	return id, err
}

// UpdateParamStats updates running stats on a param_configs row.
func (s *Store) UpdateParamStats(ctx context.Context, configID int, winRate, avgPnl float64, sampleCount int) error {
	_, err := s.Pool.Exec(
		ctx,
		`UPDATE param_configs SET win_rate = $1, avg_pnl = $2, sample_count = $3, updated_at = NOW() WHERE id = $4`,
		winRate, avgPnl, sampleCount, configID,
	)
	return err
}

// GetActiveConfig returns the active ParamConfig for a strategy.
func (s *Store) GetActiveConfig(ctx context.Context, strategyName string) (*ParamConfig, error) {
	var pc ParamConfig
	var raw []byte
	err := s.Pool.QueryRow(
		ctx,
		`SELECT id, strategy_name, params, win_rate, avg_pnl, sample_count, is_active, created_at, updated_at
		 FROM param_configs WHERE strategy_name = $1 AND is_active = TRUE LIMIT 1`,
		strategyName,
	).Scan(&pc.ID, &pc.StrategyName, &raw, &pc.WinRate, &pc.AvgPnL, &pc.SampleCount, &pc.IsActive, &pc.CreatedAt, &pc.UpdatedAt)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(raw, &pc.Params)
	return &pc, nil
}

// GetAllConfigs returns all ParamConfig rows for a strategy.
func (s *Store) GetAllConfigs(ctx context.Context, strategyName string) ([]ParamConfig, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, strategy_name, params, win_rate, avg_pnl, sample_count, is_active, created_at, updated_at
		 FROM param_configs WHERE strategy_name = $1 ORDER BY id ASC`,
		strategyName,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ParamConfig
	for rows.Next() {
		var pc ParamConfig
		var raw []byte
		if err := rows.Scan(&pc.ID, &pc.StrategyName, &raw, &pc.WinRate, &pc.AvgPnL, &pc.SampleCount, &pc.IsActive, &pc.CreatedAt, &pc.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &pc.Params)
		out = append(out, pc)
	}
	return out, rows.Err()
}

// PromoteConfig activates configID and deactivates sibling configs for the same strategy.
func (s *Store) PromoteConfig(ctx context.Context, configID int) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var strategyName string
	if err := tx.QueryRow(ctx, `SELECT strategy_name FROM param_configs WHERE id = $1`, configID).Scan(&strategyName); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE param_configs SET is_active = FALSE, updated_at = NOW() WHERE strategy_name = $1`, strategyName); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE param_configs SET is_active = TRUE, updated_at = NOW() WHERE id = $1`, configID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CreateABTest creates a running A/B test row.
func (s *Store) CreateABTest(ctx context.Context, testName string, variantA, variantB map[string]any) (int, error) {
	rawA, _ := json.Marshal(variantA)
	rawB, _ := json.Marshal(variantB)
	var id int
	err := s.Pool.QueryRow(
		ctx,
		`INSERT INTO ab_tests (test_name, variant_a, variant_b) VALUES ($1, $2::jsonb, $3::jsonb) RETURNING id`,
		testName, string(rawA), string(rawB),
	).Scan(&id)
	return id, err
}

// RecordABResult increments wins/pnl for variant "A" or "B".
func (s *Store) RecordABResult(ctx context.Context, testID int, variant string, won bool, pnl float64) error {
	winInc := 0
	if won {
		winInc = 1
	}
	switch variant {
	case "A", "a":
		_, err := s.Pool.Exec(ctx, `UPDATE ab_tests SET a_wins = a_wins + $1, a_total_pnl = a_total_pnl + $2 WHERE id = $3`, winInc, pnl, testID)
		return err
	case "B", "b":
		_, err := s.Pool.Exec(ctx, `UPDATE ab_tests SET b_wins = b_wins + $1, b_total_pnl = b_total_pnl + $2 WHERE id = $3`, winInc, pnl, testID)
		return err
	default:
		return fmt.Errorf("invalid variant %q", variant)
	}
}

// GetRunningTests returns all ab_tests with status = 'running'.
func (s *Store) GetRunningTests(ctx context.Context) ([]ABTest, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, test_name, variant_a, variant_b, a_wins, b_wins, a_total_pnl, b_total_pnl, status, started_at, ended_at
		 FROM ab_tests WHERE status = 'running' ORDER BY started_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ABTest
	for rows.Next() {
		var t ABTest
		var rawA, rawB []byte
		if err := rows.Scan(&t.ID, &t.TestName, &rawA, &rawB, &t.AWins, &t.BWins, &t.ATotalPnL, &t.BTotalPnL, &t.Status, &t.StartedAt, &t.EndedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(rawA, &t.VariantA)
		_ = json.Unmarshal(rawB, &t.VariantB)
		out = append(out, t)
	}
	return out, rows.Err()
}

// EndTest marks an A/B test as concluded.
func (s *Store) EndTest(ctx context.Context, testID int, winner string) error {
	status := "completed_" + winner
	_, err := s.Pool.Exec(ctx, `UPDATE ab_tests SET status = $1, ended_at = NOW() WHERE id = $2`, status, testID)
	return err
}

// InsertSectorData inserts a sector snapshot row.
func (s *Store) InsertSectorData(ctx context.Context, data SectorData) error {
	gainers, _ := json.Marshal(data.TopGainers)
	losers, _ := json.Marshal(data.TopLosers)
	_, err := s.Pool.Exec(
		ctx,
		`INSERT INTO sector_data (sector_name, index_value, change_pct, volume, top_gainers, top_losers)
		 VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb)`,
		data.SectorName, data.IndexValue, data.ChangePct, data.Volume, string(gainers), string(losers),
	)
	return err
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
		_ = json.Unmarshal(gRaw, &d.TopGainers)
		_ = json.Unmarshal(lRaw, &d.TopLosers)
		out = append(out, d)
	}
	return out, rows.Err()
}

// GetSectorHistory returns recent sector snapshots over the last N days.
func (s *Store) GetSectorHistory(ctx context.Context, sectorName string, days int) ([]SectorData, error) {
	if days <= 0 {
		days = 20
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -days)
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, sector_name, index_value, change_pct, volume, top_gainers, top_losers, captured_at
		 FROM sector_data WHERE sector_name = $1 AND captured_at >= $2 ORDER BY captured_at DESC`,
		sectorName, cutoff,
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
		_ = json.Unmarshal(gRaw, &d.TopGainers)
		_ = json.Unmarshal(lRaw, &d.TopLosers)
		out = append(out, d)
	}
	return out, rows.Err()
}

// UpsertSRLevel inserts a support/resistance level.
func (s *Store) UpsertSRLevel(ctx context.Context, symbol, levelType string, price float64, timeframe string) error {
	_, err := s.Pool.Exec(
		ctx,
		`INSERT INTO support_resistance_levels (symbol, level_type, price, timeframe) VALUES ($1, $2, $3, $4)`,
		symbol, levelType, price, timeframe,
	)
	return err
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

// IncrementSRStrength increments touch strength on an existing S/R level.
func (s *Store) IncrementSRStrength(ctx context.Context, levelID int) error {
	_, err := s.Pool.Exec(ctx, `UPDATE support_resistance_levels SET strength = strength + 1 WHERE id = $1`, levelID)
	return err
}

// InsertBreadth inserts a market_breadth row.
func (s *Store) InsertBreadth(ctx context.Context, b MarketBreadth) error {
	_, err := s.Pool.Exec(
		ctx,
		`INSERT INTO market_breadth (advances, declines, unchanged, advance_volume, decline_volume, new_highs, new_lows)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		b.Advances, b.Declines, b.Unchanged, b.AdvanceVolume, b.DeclineVolume, b.NewHighs, b.NewLows,
	)
	return err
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

// InsertNewsEvent persists a classified news event.
func (s *Store) InsertNewsEvent(ctx context.Context, ev NewsEvent) error {
	_, err := s.Pool.Exec(
		ctx,
		`INSERT INTO news_events (event_type, headline, impact_score, affected_symbols, source, source_weight, published_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		ev.EventType, ev.Headline, ev.ImpactScore, ev.AffectedSymbols, ev.Source, ev.SourceWeight, ev.PublishedAt,
	)
	return err
}

// GetRecentEvents returns news events captured in the last N hours.
func (s *Store) GetRecentEvents(ctx context.Context, hours int) ([]NewsEvent, error) {
	if hours <= 0 {
		hours = 24
	}
	cutoff := time.Now().UTC().Add(-time.Duration(hours) * time.Hour)
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, event_type, headline, impact_score, affected_symbols, source, source_weight, published_at, captured_at
		 FROM news_events WHERE captured_at >= $1 ORDER BY captured_at DESC`,
		cutoff,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNewsEvents(rows)
}

// GetEventsByType returns news events of eventType since `since`.
func (s *Store) GetEventsByType(ctx context.Context, eventType string, since time.Time) ([]NewsEvent, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, event_type, headline, impact_score, affected_symbols, source, source_weight, published_at, captured_at
		 FROM news_events WHERE event_type = $1 AND captured_at >= $2 ORDER BY captured_at DESC`,
		eventType, since,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNewsEvents(rows)
}

func scanNewsEvents(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]NewsEvent, error) {
	var out []NewsEvent
	for rows.Next() {
		var ev NewsEvent
		if err := rows.Scan(&ev.ID, &ev.EventType, &ev.Headline, &ev.ImpactScore, &ev.AffectedSymbols, &ev.Source, &ev.SourceWeight, &ev.PublishedAt, &ev.CapturedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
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

// UpdateWatchlistNotes updates notes for a watchlist symbol.
func (s *Store) UpdateWatchlistNotes(ctx context.Context, symbol, notes string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE watchlist SET notes = $1 WHERE symbol = $2`, notes, symbol)
	return err
}
