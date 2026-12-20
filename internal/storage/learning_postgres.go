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
		_ = json.Unmarshal(condBytes, &p.Conditions) // a JSON column this service wrote; a bad value leaves the field empty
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
	_ = json.Unmarshal(raw, &pc.Params) // a JSON column this service wrote; a bad value leaves the field empty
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
		_ = json.Unmarshal(raw, &pc.Params) // a JSON column this service wrote; a bad value leaves the field empty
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
	defer func() { _ = tx.Rollback(ctx) }() // Rollback after Commit is a no-op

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
	rawA, _ := json.Marshal(variantA) // plain data: Marshal cannot fail
	rawB, _ := json.Marshal(variantB) // plain data: Marshal cannot fail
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
		_ = json.Unmarshal(rawA, &t.VariantA) // a JSON column this service wrote; a bad value leaves the field empty
		_ = json.Unmarshal(rawB, &t.VariantB) // a JSON column this service wrote; a bad value leaves the field empty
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
