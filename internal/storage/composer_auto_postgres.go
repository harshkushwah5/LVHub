package storage

import (
	"context"
	"encoding/json"
	"time"
)

// GetControls returns the singleton composer_controls row.
func (s *Store) GetControls(ctx context.Context) (*ComposerControls, error) {
	var c ComposerControls
	err := s.Pool.QueryRow(
		ctx,
		`SELECT auto_generation_enabled, auto_promotion_enabled, paused_at, COALESCE(paused_reason, ''), COALESCE(updated_by, ''), updated_at
		 FROM composer_controls WHERE id = 1`,
	).Scan(&c.AutoGenerationEnabled, &c.AutoPromotionEnabled, &c.PausedAt, &c.PausedReason, &c.UpdatedBy, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// UpdateControls updates composer_controls.
func (s *Store) UpdateControls(ctx context.Context, autoGen, autoPromote bool, pausedReason, updatedBy string) error {
	if !autoGen {
		_, err := s.Pool.Exec(
			ctx,
			`UPDATE composer_controls
			 SET auto_generation_enabled = $1, auto_promotion_enabled = $2, paused_at = NOW(), paused_reason = $3, updated_by = $4, updated_at = NOW()
			 WHERE id = 1`,
			autoGen, autoPromote, pausedReason, updatedBy,
		)
		return err
	}
	_, err := s.Pool.Exec(
		ctx,
		`UPDATE composer_controls
		 SET auto_generation_enabled = $1, auto_promotion_enabled = $2, paused_at = NULL, paused_reason = $3, updated_by = $4, updated_at = NOW()
		 WHERE id = 1`,
		autoGen, autoPromote, pausedReason, updatedBy,
	)
	return err
}

// LogGeneration inserts a composer_generations record.
func (s *Store) LogGeneration(ctx context.Context, gen ComposerGeneration) error {
	raw, _ := json.Marshal(gen.Summary) // plain data: Marshal cannot fail
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	_, err := s.Pool.Exec(
		ctx,
		`INSERT INTO composer_generations (trigger, parents_considered, children_created, children_rejected_dup, children_rejected_invalid, summary)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		gen.Trigger, gen.ParentsConsidered, gen.ChildrenCreated, gen.ChildrenRejectedDup, gen.ChildrenRejectedInvalid, raw,
	)
	return err
}

// GetRecentGenerations returns recent composer_generations rows.
func (s *Store) GetRecentGenerations(ctx context.Context, limit int) ([]ComposerGeneration, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, run_at, trigger, parents_considered, children_created, children_rejected_dup, children_rejected_invalid, summary
		 FROM composer_generations
		 ORDER BY run_at DESC LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ComposerGeneration
	for rows.Next() {
		var g ComposerGeneration
		var raw []byte
		if err := rows.Scan(&g.ID, &g.RunAt, &g.Trigger, &g.ParentsConsidered, &g.ChildrenCreated, &g.ChildrenRejectedDup, &g.ChildrenRejectedInvalid, &raw); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &g.Summary) // a JSON column this service wrote; a bad value leaves the field empty
		out = append(out, g)
	}
	return out, rows.Err()
}

// CountGenerationsInRange sums children_created between start and end.
func (s *Store) CountGenerationsInRange(ctx context.Context, start, end time.Time) (int, error) {
	var total int
	err := s.Pool.QueryRow(
		ctx,
		`SELECT COALESCE(SUM(children_created), 0) FROM composer_generations WHERE run_at >= $1 AND run_at <= $2`,
		start, end,
	).Scan(&total)
	return total, err
}

// CountChildrenFromParentInRange counts generated strategies created from parentID in [start, end].
func (s *Store) CountChildrenFromParentInRange(ctx context.Context, parentID int, start, end time.Time) (int, error) {
	var count int
	err := s.Pool.QueryRow(
		ctx,
		`SELECT COUNT(*) FROM generated_strategies WHERE parent_id = $1 AND created_at >= $2 AND created_at <= $3`,
		parentID, start, end,
	).Scan(&count)
	return count, err
}

// GetStrategiesByStatus returns strategies matching status.
func (s *Store) GetStrategiesByStatus(ctx context.Context, status string) ([]GeneratedStrategy, error) {
	return s.ListStrategies(ctx, status)
}

// GetPaperPositionsClosedOn returns closed paper positions on the given UTC date.
func (s *Store) GetPaperPositionsClosedOn(ctx context.Context, date time.Time) ([]PaperPosition, error) {
	start := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, COALESCE(signal_id, 0), symbol, option_type, strike, expiry, entry_premium, lot_size, lots,
		        stop_loss, target, current_premium, unrealized_pnl, realized_pnl, status,
		        opened_at, closed_at, COALESCE(close_reason, ''), COALESCE(exit_premium, 0), last_tick_at, metadata
		 FROM paper_positions
		 WHERE status <> 'open' AND closed_at >= $1 AND closed_at < $2`,
		start, end,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPaperPositions(rows)
}

// GetEvaluationsFiredOn returns fired evaluations on the given UTC date.
func (s *Store) GetEvaluationsFiredOn(ctx context.Context, date time.Time) ([]StrategyEvaluation, error) {
	start := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, strategy_id, symbol, market_state, fired, COALESCE(direction, ''), confidence, evaluated_at
		 FROM strategy_evaluations
		 WHERE fired = TRUE AND evaluated_at >= $1 AND evaluated_at < $2`,
		start, end,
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

// UpsertAttribution inserts or updates daily attribution for a strategy.
func (s *Store) UpsertAttribution(ctx context.Context, attr StrategyAttribution) error {
	if attr.StrategyID <= 0 {
		return nil
	}
	_, err := s.Pool.Exec(
		ctx,
		`INSERT INTO strategy_attribution (strategy_id, date, contributed_pnl, contributed_trades, fired_without_trade)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (strategy_id, date) DO UPDATE SET
			contributed_pnl = EXCLUDED.contributed_pnl,
			contributed_trades = EXCLUDED.contributed_trades,
			fired_without_trade = EXCLUDED.fired_without_trade`,
		attr.StrategyID, attr.Date.Format("2006-01-02"), attr.ContributedPnL, attr.ContributedTrades, attr.FiredWithoutTrade,
	)
	return err
}

// GetAttributionRange returns aggregated attribution per strategy between from and to.
func (s *Store) GetAttributionRange(ctx context.Context, from, to time.Time) ([]StrategyAttribution, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT a.strategy_id, g.name, MAX(a.date), COALESCE(SUM(a.contributed_pnl), 0), COALESCE(SUM(a.contributed_trades), 0), COALESCE(SUM(a.fired_without_trade), 0)
		 FROM strategy_attribution a
		 JOIN generated_strategies g ON g.id = a.strategy_id
		 WHERE a.date >= $1 AND a.date <= $2
		 GROUP BY a.strategy_id, g.name
		 ORDER BY SUM(a.contributed_pnl) DESC`,
		from.Format("2006-01-02"), to.Format("2006-01-02"),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StrategyAttribution
	for rows.Next() {
		var a StrategyAttribution
		if err := rows.Scan(&a.StrategyID, &a.StrategyName, &a.Date, &a.ContributedPnL, &a.ContributedTrades, &a.FiredWithoutTrade); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetTradesByStrategy returns the last `limit` closed paper trades for strategyID ordered oldest->newest.
func (s *Store) GetTradesByStrategy(ctx context.Context, strategyID int, limit int) ([]StrategyTradeOutcome, error) {
	if limit <= 0 {
		limit = 60
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, realized_pnl, closed_at
		 FROM (
			SELECT id, realized_pnl, closed_at
			FROM paper_positions
			WHERE status <> 'open' AND (metadata->>'strategy_id')::int = $1 AND closed_at IS NOT NULL
			ORDER BY closed_at DESC LIMIT $2
		 ) sub
		 ORDER BY closed_at ASC`,
		strategyID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StrategyTradeOutcome
	for rows.Next() {
		var t StrategyTradeOutcome
		if err := rows.Scan(&t.PositionID, &t.PnL, &t.ClosedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// LogOverfitAlert inserts an overfitting_alerts row.
func (s *Store) LogOverfitAlert(ctx context.Context, strategyID int, trainWR, recentWR, divergence float64, action string) error {
	_, err := s.Pool.Exec(
		ctx,
		`INSERT INTO overfitting_alerts (strategy_id, train_win_rate, recent_win_rate, divergence_pct, action_taken)
		 VALUES ($1, $2, $3, $4, $5)`,
		strategyID, trainWR, recentWR, divergence, action,
	)
	return err
}

// GetOverfitAlerts returns recent overfitting_alerts rows.
func (s *Store) GetOverfitAlerts(ctx context.Context, limit int) ([]OverfitAlert, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, strategy_id, detected_at, train_win_rate, recent_win_rate, divergence_pct, action_taken
		 FROM overfitting_alerts
		 ORDER BY detected_at DESC LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OverfitAlert
	for rows.Next() {
		var a OverfitAlert
		if err := rows.Scan(&a.ID, &a.StrategyID, &a.DetectedAt, &a.TrainWinRate, &a.RecentWinRate, &a.DivergencePct, &a.ActionTaken); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
