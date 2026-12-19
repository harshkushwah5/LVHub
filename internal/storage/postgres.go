package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
)

// ResearchReportRow represents a row in research_reports.
type ResearchReportRow struct {
	ID         int64                  `json:"id"`
	AgentName  string                 `json:"agent_name"`
	ReportType string                 `json:"report_type"`
	Symbol     string                 `json:"symbol"`
	Data       map[string]interface{} `json:"data"`
	Confidence float64                `json:"confidence"`
	CreatedAt  time.Time              `json:"created_at"`
}

// AgentSignalRow represents a row in agent_signals.
type AgentSignalRow struct {
	ID         int64                  `json:"id"`
	AgentName  string                 `json:"agent_name"`
	SignalType string                 `json:"signal_type"`
	Symbol     string                 `json:"symbol"`
	Direction  string                 `json:"direction"`
	Strength   float64                `json:"strength"`
	Metadata   map[string]interface{} `json:"metadata"`
	CreatedAt  time.Time              `json:"created_at"`
}

// OptionsSnapshotRow represents a row in options_chain_snapshots.
type OptionsSnapshotRow struct {
	ID         int64     `json:"id"`
	Symbol     string    `json:"symbol"`
	Expiry     time.Time `json:"expiry"`
	Strike     float64   `json:"strike"`
	OptionType string    `json:"option_type"`
	OI         int       `json:"oi"`
	Volume     int       `json:"volume"`
	IV         float64   `json:"iv"`
	LTP        float64   `json:"ltp"`
	ChangeOI   int       `json:"change_oi"`
	Bid        float64   `json:"bid"`
	Ask        float64   `json:"ask"`
	SpreadPct  float64   `json:"spread_pct"`
	LotSize    int       `json:"lot_size"`
	Token      string    `json:"token"`
	CapturedAt time.Time `json:"captured_at"`
}

// StrategyResultRow represents a row in strategy_results.
type StrategyResultRow struct {
	ID           int64                  `json:"id"`
	StrategyName string                 `json:"strategy_name"`
	Symbol       string                 `json:"symbol"`
	EntryPrice   float64                `json:"entry_price"`
	ExitPrice    float64                `json:"exit_price"`
	PnL          float64                `json:"pnl"`
	Result       map[string]interface{} `json:"result"`
	TestedAt     time.Time              `json:"tested_at"`
}

// LearningRecordRow represents a row in learning_records.
type LearningRecordRow struct {
	ID          int64                  `json:"id"`
	AgentName   string                 `json:"agent_name"`
	PatternType string                 `json:"pattern_type"`
	Observation map[string]interface{} `json:"observation"`
	Accuracy    float64                `json:"accuracy"`
	SampleCount int                    `json:"sample_count"`
	UpdatedAt   time.Time              `json:"updated_at"`
}

// Store wraps a pgxpool.Pool for LVHub PostgreSQL persistence.
type Store struct {
	Pool *pgxpool.Pool
}

// CheckDatabaseSSL warns or fails if a non-local PostgreSQL connection lacks sslmode=require or sslmode=verify-full.
func CheckDatabaseSSL(databaseURL, appEnv string, log zerolog.Logger) error {
	u, err := url.Parse(databaseURL)
	if err != nil {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	isLocal := host == "" || host == "localhost" || host == "127.0.0.1" || host == "::1"
	if isLocal {
		return nil
	}
	sslMode := strings.ToLower(u.Query().Get("sslmode"))
	if sslMode != "require" && sslMode != "verify-full" {
		msg := "non-local PostgreSQL connection does not enforce sslmode=require or sslmode=verify-full"
		if strings.EqualFold(appEnv, "production") {
			return fmt.Errorf("%s", msg)
		}
		log.Warn().Str("host", host).Str("sslmode", sslMode).Msg(msg)
	}
	return nil
}

// NewPostgresStore connects to PostgreSQL with min 2 / max 10 conns, 30m max lifetime, 5m idle.
func NewPostgresStore(ctx context.Context, databaseURL string) (*Store, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	cfg.MinConns = 2
	cfg.MaxConns = 10
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect postgres pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return &Store{Pool: pool}, nil
}

// Close closes the underlying pgxpool.Pool.
func (s *Store) Close() {
	if s != nil && s.Pool != nil {
		s.Pool.Close()
	}
}

// RunMigrations applies SQL migrations from migrationsDir using golang-migrate/pgx5.
func RunMigrations(databaseURL, migrationsDir string) error {
	if migrationsDir == "" {
		migrationsDir = filepath.Join("internal", "storage", "migrations")
	}
	absDir, err := filepath.Abs(migrationsDir)
	if err != nil {
		return err
	}
	srcURL := "file://" + filepath.ToSlash(absDir)
	pgxURL := strings.Replace(databaseURL, "postgres://", "pgx5://", 1)
	pgxURL = strings.Replace(pgxURL, "postgresql://", "pgx5://", 1)

	m, err := migrate.New(srcURL, pgxURL)
	if err != nil {
		return fmt.Errorf("init migrate: %w", err)
	}
	defer func() { _, _ = m.Close() }()

	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("run migrations up: %w", err)
	}
	return nil
}

// InsertReport stores an agent research report.
func (s *Store) InsertReport(ctx context.Context, agentName, reportType, symbol string, data map[string]interface{}, confidence float64) (int64, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.Pool.QueryRow(
		ctx,
		`INSERT INTO research_reports (agent_name, report_type, symbol, data, confidence)
		 VALUES ($1, $2, $3, $4::jsonb, $5) RETURNING id`,
		agentName, reportType, symbol, string(raw), confidence,
	).Scan(&id)
	return id, err
}

// GetLatestReports returns the latest N research reports.
func (s *Store) GetLatestReports(ctx context.Context, limit int) ([]ResearchReportRow, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, agent_name, report_type, symbol, data, confidence, created_at
		 FROM research_reports ORDER BY created_at DESC LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ResearchReportRow
	for rows.Next() {
		var r ResearchReportRow
		var raw []byte
		if err := rows.Scan(&r.ID, &r.AgentName, &r.ReportType, &r.Symbol, &raw, &r.Confidence, &r.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &r.Data)
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetReportsByAgent returns recent reports for a specific agent.
func (s *Store) GetReportsByAgent(ctx context.Context, agentName string, limit int) ([]ResearchReportRow, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, agent_name, report_type, symbol, data, confidence, created_at
		 FROM research_reports WHERE agent_name = $1 ORDER BY created_at DESC LIMIT $2`,
		agentName, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ResearchReportRow
	for rows.Next() {
		var r ResearchReportRow
		var raw []byte
		if err := rows.Scan(&r.ID, &r.AgentName, &r.ReportType, &r.Symbol, &raw, &r.Confidence, &r.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &r.Data)
		out = append(out, r)
	}
	return out, rows.Err()
}

// InsertSignal inserts a generated agent signal.
func (s *Store) InsertSignal(ctx context.Context, agentName, signalType, symbol, direction string, strength float64, metadata map[string]interface{}) (int64, error) {
	if metadata == nil {
		metadata = map[string]interface{}{}
	}
	raw, err := json.Marshal(metadata)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.Pool.QueryRow(
		ctx,
		`INSERT INTO agent_signals (agent_name, signal_type, symbol, direction, strength, metadata)
		 VALUES ($1, $2, $3, $4, $5, $6::jsonb) RETURNING id`,
		agentName, signalType, symbol, direction, strength, string(raw),
	).Scan(&id)
	return id, err
}

// GetActiveSignals returns recent agent signals.
func (s *Store) GetActiveSignals(ctx context.Context, limit int) ([]AgentSignalRow, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, agent_name, signal_type, symbol, direction, strength, metadata, created_at
		 FROM agent_signals ORDER BY created_at DESC LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSignals(rows)
}

// GetSignalsBySymbol returns recent signals for a specific symbol.
func (s *Store) GetSignalsBySymbol(ctx context.Context, symbol string, limit int) ([]AgentSignalRow, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, agent_name, signal_type, symbol, direction, strength, metadata, created_at
		 FROM agent_signals WHERE symbol = $1 ORDER BY created_at DESC LIMIT $2`,
		symbol, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSignals(rows)
}

func scanSignals(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]AgentSignalRow, error) {
	var out []AgentSignalRow
	for rows.Next() {
		var r AgentSignalRow
		var raw []byte
		if err := rows.Scan(&r.ID, &r.AgentName, &r.SignalType, &r.Symbol, &r.Direction, &r.Strength, &raw, &r.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &r.Metadata)
		out = append(out, r)
	}
	return out, rows.Err()
}

// InsertOptionsSnapshot inserts a strike row into options_chain_snapshots.
func (s *Store) InsertOptionsSnapshot(ctx context.Context, row OptionsSnapshotRow) (int64, error) {
	lotSize := row.LotSize
	if lotSize <= 0 {
		lotSize = clients.ResolveLotSize(ctx, row.Symbol, "options_chain_snapshots insert")
	}
	// One cycle's rows must share one captured_at, or GetLatestOptionsSnapshot (MAX(captured_at)) returns a single row.
	var capturedAt any
	if !row.CapturedAt.IsZero() {
		capturedAt = row.CapturedAt
	}
	var id int64
	err := s.Pool.QueryRow(
		ctx,
		`INSERT INTO options_chain_snapshots
		 (symbol, expiry, strike, option_type, oi, volume, iv, ltp, change_oi, bid, ask, spread_pct, lot_size, token, captured_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, COALESCE($15::timestamptz, NOW())) RETURNING id`,
		row.Symbol, row.Expiry, row.Strike, row.OptionType, row.OI, row.Volume, row.IV, row.LTP, row.ChangeOI,
		row.Bid, row.Ask, row.SpreadPct, lotSize, row.Token, capturedAt,
	).Scan(&id)
	return id, err
}

// GetLatestOptionsSnapshot returns the most recent captured options strikes for a symbol.
func (s *Store) GetLatestOptionsSnapshot(ctx context.Context, symbol string) ([]OptionsSnapshotRow, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, symbol, expiry, strike, option_type, oi, volume, iv, ltp, change_oi,
		        COALESCE(bid, 0), COALESCE(ask, 0), COALESCE(spread_pct, 0), COALESCE(lot_size, 0), COALESCE(token, ''), captured_at
		 FROM options_chain_snapshots
		 WHERE symbol = $1
		   AND captured_at = (SELECT MAX(captured_at) FROM options_chain_snapshots WHERE symbol = $1)
		 ORDER BY strike ASC, option_type ASC`,
		symbol,
	)
	if err != nil {
		return nil, err
	}
	return s.scanOptionsSnapshots(ctx, rows)
}

// GetOptionsSnapshotsRange returns every snapshot row for symbol captured in [from, to], oldest
// cycle first. It reads the (symbol, captured_at) index.
func (s *Store) GetOptionsSnapshotsRange(ctx context.Context, symbol string, from, to time.Time) ([]OptionsSnapshotRow, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, symbol, expiry, strike, option_type, oi, volume, iv, ltp, change_oi,
		        COALESCE(bid, 0), COALESCE(ask, 0), COALESCE(spread_pct, 0), COALESCE(lot_size, 0), COALESCE(token, ''), captured_at
		 FROM options_chain_snapshots
		 WHERE symbol = $1 AND captured_at BETWEEN $2 AND $3
		 ORDER BY captured_at ASC, expiry ASC, strike ASC, option_type ASC`,
		symbol, from, to,
	)
	if err != nil {
		return nil, err
	}
	return s.scanOptionsSnapshots(ctx, rows)
}

func (s *Store) scanOptionsSnapshots(ctx context.Context, rows pgx.Rows) ([]OptionsSnapshotRow, error) {
	defer rows.Close()

	var out []OptionsSnapshotRow
	for rows.Next() {
		var r OptionsSnapshotRow
		if err := rows.Scan(
			&r.ID, &r.Symbol, &r.Expiry, &r.Strike, &r.OptionType, &r.OI, &r.Volume, &r.IV, &r.LTP, &r.ChangeOI,
			&r.Bid, &r.Ask, &r.SpreadPct, &r.LotSize, &r.Token, &r.CapturedAt,
		); err != nil {
			return nil, err
		}
		if r.LotSize <= 0 {
			r.LotSize = clients.ResolveLotSize(ctx, r.Symbol, "options_chain_snapshots read")
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetPCRHistory returns the last N OI PCR values from options_analysis reports.
func (s *Store) GetPCRHistory(ctx context.Context, symbol string, limit int) ([]float64, error) {
	if limit <= 0 {
		limit = 5
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT COALESCE((data->>'oi_pcr')::float8, 0)
		 FROM research_reports
		 WHERE agent_name = 'options_chain' AND report_type = 'options_analysis' AND symbol = $1
		 ORDER BY created_at DESC LIMIT $2`,
		symbol, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []float64
	for rows.Next() {
		var v float64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetIVHistory returns the last N ATM IV values (default 20 days) from options_analysis reports.
func (s *Store) GetIVHistory(ctx context.Context, symbol string, limit int) ([]float64, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT COALESCE((data->>'atm_iv')::float8, 0)
		 FROM research_reports
		 WHERE agent_name = 'options_chain' AND report_type = 'options_analysis' AND symbol = $1
		 ORDER BY created_at DESC LIMIT $2`,
		symbol, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []float64
	for rows.Next() {
		var v float64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		if v > 0 {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

// InsertStrategyResult stores a strategy backtest result row.
func (s *Store) InsertStrategyResult(ctx context.Context, row StrategyResultRow) (int64, error) {
	raw, err := json.Marshal(row.Result)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.Pool.QueryRow(
		ctx,
		`INSERT INTO strategy_results (strategy_name, symbol, entry_price, exit_price, pnl, result)
		 VALUES ($1, $2, $3, $4, $5, $6::jsonb) RETURNING id`,
		row.StrategyName, row.Symbol, row.EntryPrice, row.ExitPrice, row.PnL, string(raw),
	).Scan(&id)
	return id, err
}

// GetStrategyPerformance returns recent strategy backtest results.
func (s *Store) GetStrategyPerformance(ctx context.Context, limit int) ([]StrategyResultRow, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, strategy_name, symbol, entry_price, exit_price, pnl, result, tested_at
		 FROM strategy_results ORDER BY tested_at DESC LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []StrategyResultRow
	for rows.Next() {
		var r StrategyResultRow
		var raw []byte
		if err := rows.Scan(&r.ID, &r.StrategyName, &r.Symbol, &r.EntryPrice, &r.ExitPrice, &r.PnL, &raw, &r.TestedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &r.Result)
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpsertLearningRecord inserts or updates a learning observation for an agent+pattern.
func (s *Store) UpsertLearningRecord(ctx context.Context, agentName, patternType string, observation map[string]interface{}, accuracy float64, sampleCount int) error {
	raw, err := json.Marshal(observation)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(
		ctx,
		`INSERT INTO learning_records (agent_name, pattern_type, observation, accuracy, sample_count, updated_at)
		 VALUES ($1, $2, $3::jsonb, $4, $5, NOW())
		 ON CONFLICT (agent_name, pattern_type) DO UPDATE SET
			observation = EXCLUDED.observation,
			accuracy = EXCLUDED.accuracy,
			sample_count = EXCLUDED.sample_count,
			updated_at = NOW()`,
		agentName, patternType, string(raw), accuracy, sampleCount,
	)
	return err
}

// GetLearningRecords fetches learning records for an agent.
func (s *Store) GetLearningRecords(ctx context.Context, agentName string) ([]LearningRecordRow, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, agent_name, pattern_type, observation, accuracy, sample_count, updated_at
		 FROM learning_records WHERE agent_name = $1 ORDER BY updated_at DESC`,
		agentName,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LearningRecordRow
	for rows.Next() {
		var r LearningRecordRow
		var raw []byte
		if err := rows.Scan(&r.ID, &r.AgentName, &r.PatternType, &raw, &r.Accuracy, &r.SampleCount, &r.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &r.Observation)
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetDailyPnL returns today's realized PnL sum from strategy_results.
func (s *Store) GetDailyPnL(ctx context.Context) (float64, error) {
	var pnl float64
	err := s.Pool.QueryRow(
		ctx,
		`SELECT COALESCE(SUM(pnl), 0) FROM strategy_results WHERE tested_at::date = CURRENT_DATE`,
	).Scan(&pnl)
	return pnl, err
}
