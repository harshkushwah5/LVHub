package storage

import (
	"context"
	"math"
	"time"
)

// InsertGeneratedStrategy inserts a new generated strategy with status='paper' and returns its ID.
func (s *Store) InsertGeneratedStrategy(ctx context.Context, name, desc string, spec []byte, parentID *int, createdBy string) (int, error) {
	if createdBy == "" {
		createdBy = "manual"
	}
	var id int
	err := s.Pool.QueryRow(
		ctx,
		`INSERT INTO generated_strategies (name, description, spec, parent_id, status, created_by)
		 VALUES ($1, $2, $3, $4, 'paper', $5)
		 RETURNING id`,
		name, desc, spec, parentID, createdBy,
	).Scan(&id)
	return id, err
}

// UpdateStrategyStatus updates status and optional retire_reason / timestamps.
func (s *Store) UpdateStrategyStatus(ctx context.Context, id int, status, reason string) error {
	switch status {
	case "live":
		_, err := s.Pool.Exec(ctx,
			`UPDATE generated_strategies SET status = $1, promoted_at = NOW(), retire_reason = $2 WHERE id = $3`,
			status, reason, id,
		)
		return err
	case "retired", "disabled":
		_, err := s.Pool.Exec(ctx,
			`UPDATE generated_strategies SET status = $1, retired_at = NOW(), retire_reason = $2 WHERE id = $3`,
			status, reason, id,
		)
		return err
	default:
		_, err := s.Pool.Exec(ctx,
			`UPDATE generated_strategies SET status = $1, retire_reason = $2 WHERE id = $3`,
			status, reason, id,
		)
		return err
	}
}

// GetActiveStrategies returns all strategies in 'paper', 'live', or 'recommend_live' status.
func (s *Store) GetActiveStrategies(ctx context.Context) ([]GeneratedStrategy, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, name, COALESCE(description, ''), spec, parent_id, status, created_by, created_at, promoted_at, retired_at, COALESCE(retire_reason, '')
		 FROM generated_strategies
		 WHERE status IN ('paper', 'live', 'recommend_live')
		 ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanGeneratedStrategies(rows)
}

// ListStrategies returns generated strategies filtered by status (or all if status == "" or "all").
func (s *Store) ListStrategies(ctx context.Context, status string) ([]GeneratedStrategy, error) {
	if status == "" || status == "all" {
		rows, err := s.Pool.Query(
			ctx,
			`SELECT id, name, COALESCE(description, ''), spec, parent_id, status, created_by, created_at, promoted_at, retired_at, COALESCE(retire_reason, '')
			 FROM generated_strategies
			 ORDER BY created_at DESC`,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanGeneratedStrategies(rows)
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, name, COALESCE(description, ''), spec, parent_id, status, created_by, created_at, promoted_at, retired_at, COALESCE(retire_reason, '')
		 FROM generated_strategies
		 WHERE status = $1
		 ORDER BY created_at DESC`,
		status,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanGeneratedStrategies(rows)
}

// GetStrategyByID returns a generated strategy by ID.
func (s *Store) GetStrategyByID(ctx context.Context, id int) (*GeneratedStrategy, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, name, COALESCE(description, ''), spec, parent_id, status, created_by, created_at, promoted_at, retired_at, COALESCE(retire_reason, '')
		 FROM generated_strategies WHERE id = $1`,
		id,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, err := scanGeneratedStrategies(rows)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return &out[0], nil
}

// GetStrategyByName returns a generated strategy by unique name.
func (s *Store) GetStrategyByName(ctx context.Context, name string) (*GeneratedStrategy, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, name, COALESCE(description, ''), spec, parent_id, status, created_by, created_at, promoted_at, retired_at, COALESCE(retire_reason, '')
		 FROM generated_strategies WHERE name = $1`,
		name,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, err := scanGeneratedStrategies(rows)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return &out[0], nil
}

// RecordEvaluation inserts a strategy evaluation record.
func (s *Store) RecordEvaluation(ctx context.Context, strategyID int, symbol string, state []byte, fired bool, direction string, confidence float64) error {
	_, err := s.Pool.Exec(
		ctx,
		`INSERT INTO strategy_evaluations (strategy_id, symbol, market_state, fired, direction, confidence)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		strategyID, symbol, state, fired, direction, confidence,
	)
	return err
}

// GetRecentEvaluations returns recent evaluations for strategyID ordered by evaluated_at DESC.
func (s *Store) GetRecentEvaluations(ctx context.Context, strategyID int, limit int) ([]StrategyEvaluation, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, strategy_id, symbol, market_state, fired, COALESCE(direction, ''), confidence, evaluated_at
		 FROM strategy_evaluations
		 WHERE strategy_id = $1
		 ORDER BY evaluated_at DESC LIMIT $2`,
		strategyID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StrategyEvaluation
	for rows.Next() {
		var ev StrategyEvaluation
		if err := rows.Scan(&ev.ID, &ev.StrategyID, &ev.Symbol, &ev.MarketState, &ev.Fired, &ev.Direction, &ev.Confidence, &ev.EvaluatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// ComputeAndStorePerformance computes 30d performance by joining strategy_evaluations with paper_positions/options_trades
// and upserts into strategy_performance_log.
func (s *Store) ComputeAndStorePerformance(ctx context.Context, strategyID int, periodStart, periodEnd time.Time) (*StrategyPerformance, error) {
	var fires int
	// The three counts below stay 0 when a query fails: 0 trades is never enough evidence to promote.
	_ = s.Pool.QueryRow(
		ctx,
		`SELECT COUNT(*) FROM strategy_evaluations
		 WHERE strategy_id = $1 AND fired = TRUE AND evaluated_at >= $2 AND evaluated_at <= $3`,
		strategyID, periodStart, periodEnd,
	).Scan(&fires)

	// Join closed paper_positions whose metadata->>'strategy_id' matches strategyID
	var paperTrades, wins, losses int
	var totalPnL float64
	_ = s.Pool.QueryRow(
		ctx,
		`SELECT COUNT(*),
		        COALESCE(SUM(CASE WHEN realized_pnl > 0 THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN realized_pnl <= 0 THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(realized_pnl), 0)
		 FROM paper_positions
		 WHERE status <> 'open'
		   AND opened_at >= $1 AND opened_at <= $2
		   AND (metadata->>'strategy_id')::int = $3`,
		periodStart, periodEnd, strategyID,
	).Scan(&paperTrades, &wins, &losses, &totalPnL)

	// Baseline win rate across all closed paper positions in same period
	var baseTrades, baseWins int
	_ = s.Pool.QueryRow(
		ctx,
		`SELECT COUNT(*),
		        COALESCE(SUM(CASE WHEN realized_pnl > 0 THEN 1 ELSE 0 END), 0)
		 FROM paper_positions
		 WHERE status <> 'open' AND opened_at >= $1 AND opened_at <= $2`,
		periodStart, periodEnd,
	).Scan(&baseTrades, &baseWins)

	var winRate, avgPnL, baselineWinRate, baselineDelta float64
	if paperTrades > 0 {
		winRate = float64(wins) / float64(paperTrades)
		avgPnL = totalPnL / float64(paperTrades)
	}
	if baseTrades > 0 {
		baselineWinRate = float64(baseWins) / float64(baseTrades)
		baselineDelta = winRate - baselineWinRate
	}
	pVal := twoProportionPValue(wins, paperTrades, baseWins, baseTrades)

	perf := &StrategyPerformance{
		StrategyID:    strategyID,
		PeriodStart:   periodStart,
		PeriodEnd:     periodEnd,
		Fires:         fires,
		PaperTrades:   paperTrades,
		Wins:          wins,
		Losses:        losses,
		TotalPnL:      totalPnL,
		AvgPnL:        avgPnL,
		WinRate:       winRate,
		BaselineDelta: baselineDelta,
		PValue:        pVal,
		ComputedAt:    time.Now().UTC(),
	}

	err := s.Pool.QueryRow(
		ctx,
		`INSERT INTO strategy_performance_log
		 (strategy_id, period_start, period_end, fires, paper_trades, wins, losses, total_pnl, avg_pnl, win_rate, baseline_delta, p_value, computed_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,NOW())
		 ON CONFLICT (strategy_id, period_start, period_end) DO UPDATE SET
			fires = EXCLUDED.fires,
			paper_trades = EXCLUDED.paper_trades,
			wins = EXCLUDED.wins,
			losses = EXCLUDED.losses,
			total_pnl = EXCLUDED.total_pnl,
			avg_pnl = EXCLUDED.avg_pnl,
			win_rate = EXCLUDED.win_rate,
			baseline_delta = EXCLUDED.baseline_delta,
			p_value = EXCLUDED.p_value,
			computed_at = NOW()
		 RETURNING id`,
		strategyID, periodStart.Format("2006-01-02"), periodEnd.Format("2006-01-02"),
		fires, paperTrades, wins, losses, totalPnL, avgPnL, winRate, baselineDelta, pVal,
	).Scan(&perf.ID)
	if err != nil {
		return nil, err
	}
	return perf, nil
}

// GetStrategyLeaderboard returns top strategies ordered by baseline_delta DESC.
func (s *Store) GetStrategyLeaderboard(ctx context.Context, since time.Time, minTrades int) ([]StrategyPerformance, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT l.id, l.strategy_id, g.name, g.status, l.period_start, l.period_end,
		        l.fires, l.paper_trades, l.wins, l.losses, l.total_pnl, l.avg_pnl, l.win_rate, l.baseline_delta, l.p_value, l.computed_at
		 FROM strategy_performance_log l
		 JOIN generated_strategies g ON g.id = l.strategy_id
		 WHERE l.period_end >= $1 AND l.paper_trades >= $2
		 ORDER BY l.baseline_delta DESC, l.total_pnl DESC
		 LIMIT 20`,
		since.Format("2006-01-02"), minTrades,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StrategyPerformance
	for rows.Next() {
		var p StrategyPerformance
		if err := rows.Scan(
			&p.ID, &p.StrategyID, &p.StrategyName, &p.Status, &p.PeriodStart, &p.PeriodEnd,
			&p.Fires, &p.PaperTrades, &p.Wins, &p.Losses, &p.TotalPnL, &p.AvgPnL,
			&p.WinRate, &p.BaselineDelta, &p.PValue, &p.ComputedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func scanGeneratedStrategies(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]GeneratedStrategy, error) {
	var out []GeneratedStrategy
	for rows.Next() {
		var gs GeneratedStrategy
		if err := rows.Scan(
			&gs.ID, &gs.Name, &gs.Description, &gs.Spec, &gs.ParentID,
			&gs.Status, &gs.CreatedBy, &gs.CreatedAt, &gs.PromotedAt, &gs.RetiredAt, &gs.RetireReason,
		); err != nil {
			return nil, err
		}
		out = append(out, gs)
	}
	return out, rows.Err()
}

// twoProportionPValue computes two-sided p-value for comparing two win proportions.
func twoProportionPValue(w1, n1, w2, n2 int) float64 {
	if n1 <= 0 || n2 <= 0 {
		return 1.0
	}
	p1 := float64(w1) / float64(n1)
	p2 := float64(w2) / float64(n2)
	pPool := float64(w1+w2) / float64(n1+n2)
	if pPool <= 0 || pPool >= 1 {
		return 1.0
	}
	se := math.Sqrt(pPool * (1.0 - pPool) * (1.0/float64(n1) + 1.0/float64(n2)))
	if se == 0 {
		return 1.0
	}
	z := math.Abs(p1-p2) / se
	return math.Erfc(z / math.Sqrt2)
}
