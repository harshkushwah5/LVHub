package storage

import (
	"context"
	"encoding/json"
	"time"
)

// AgentPrediction is one row of agent_predictions: an agent's call for a symbol at one research
// cycle, with its later scoring at the 30-minute and session-close horizons.
type AgentPrediction struct {
	ID           int64          `json:"id"`
	CycleAt      time.Time      `json:"cycle_at"`
	Agent        string         `json:"agent"`
	AgentVersion string         `json:"agent_version"`
	Build        string         `json:"build"`
	Symbol       string         `json:"symbol"`
	Direction    string         `json:"direction"`
	Confidence   *float64       `json:"confidence"`
	Spot         *float64       `json:"spot"`
	Details      map[string]any `json:"details"`
	Spot30m      *float64       `json:"spot_30m"`
	Move30mPct   *float64       `json:"move_30m_pct"`
	Outcome30m   *string        `json:"outcome_30m"`
	SpotClose    *float64       `json:"spot_close"`
	MoveClosePct *float64       `json:"move_close_pct"`
	OutcomeClose *string        `json:"outcome_close"`
	ScoredAt     *time.Time     `json:"scored_at"`
}

// SpotPoint is a cycle's recorded spot for a symbol.
type SpotPoint struct {
	CycleAt time.Time
	Spot    float64
}

// InsertAgentPredictions writes the cycle's rows; a row already there (same agent, symbol, cycle)
// is left alone. Returns the number inserted.
func (s *Store) InsertAgentPredictions(ctx context.Context, rows []AgentPrediction) (int, error) {
	n := 0
	for _, r := range rows {
		details := r.Details
		if details == nil {
			details = map[string]any{}
		}
		raw, err := json.Marshal(details)
		if err != nil {
			return n, err
		}
		tag, err := s.Pool.Exec(ctx,
			`INSERT INTO agent_predictions (cycle_at, agent, agent_version, build, symbol, direction, confidence, spot, details)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb)
			 ON CONFLICT (agent, symbol, cycle_at) DO NOTHING`,
			r.CycleAt, r.Agent, r.AgentVersion, r.Build, r.Symbol, r.Direction, r.Confidence, r.Spot, string(raw))
		if err != nil {
			return n, err
		}
		n += int(tag.RowsAffected())
	}
	return n, nil
}

const predictionColumns = `id, cycle_at, agent, agent_version, build, symbol, direction, confidence, spot, details,
	spot_30m, move_30m_pct, outcome_30m, spot_close, move_close_pct, outcome_close, scored_at`

func (s *Store) queryPredictions(ctx context.Context, sql string, args ...any) ([]AgentPrediction, error) {
	rows, err := s.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgentPrediction
	for rows.Next() {
		var p AgentPrediction
		var raw []byte
		if err := rows.Scan(&p.ID, &p.CycleAt, &p.Agent, &p.AgentVersion, &p.Build, &p.Symbol, &p.Direction,
			&p.Confidence, &p.Spot, &raw, &p.Spot30m, &p.Move30mPct, &p.Outcome30m, &p.SpotClose,
			&p.MoveClosePct, &p.OutcomeClose, &p.ScoredAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &p.Details) // a JSON column this service wrote; a bad value leaves the field empty
		out = append(out, p)
	}
	return out, rows.Err()
}

// UnscoredAgentPredictions returns rows not yet fully scored with cycle_at before the given time.
func (s *Store) UnscoredAgentPredictions(ctx context.Context, before time.Time) ([]AgentPrediction, error) {
	return s.queryPredictions(ctx, `SELECT `+predictionColumns+` FROM agent_predictions
		WHERE scored_at IS NULL AND cycle_at < $1 ORDER BY cycle_at`, before)
}

// AgentPredictionsSince returns every row with cycle_at at or after since.
func (s *Store) AgentPredictionsSince(ctx context.Context, since time.Time) ([]AgentPrediction, error) {
	return s.queryPredictions(ctx, `SELECT `+predictionColumns+` FROM agent_predictions
		WHERE cycle_at >= $1 ORDER BY cycle_at, agent, symbol`, since)
}

// CycleSpots returns one recorded spot per cycle for symbol in [from, to].
func (s *Store) CycleSpots(ctx context.Context, symbol string, from, to time.Time) ([]SpotPoint, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT cycle_at, MAX(spot) FROM agent_predictions
		 WHERE symbol = $1 AND spot IS NOT NULL AND cycle_at BETWEEN $2 AND $3
		 GROUP BY cycle_at ORDER BY cycle_at`, symbol, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SpotPoint
	for rows.Next() {
		var p SpotPoint
		if err := rows.Scan(&p.CycleAt, &p.Spot); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateAgentPredictionScore writes a row's scoring fields. scoredAt is set once both horizons are done.
func (s *Store) UpdateAgentPredictionScore(ctx context.Context, p AgentPrediction) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE agent_predictions SET spot_30m = $2, move_30m_pct = $3, outcome_30m = $4,
		        spot_close = $5, move_close_pct = $6, outcome_close = $7, scored_at = $8
		 WHERE id = $1`,
		p.ID, p.Spot30m, p.Move30mPct, p.Outcome30m, p.SpotClose, p.MoveClosePct, p.OutcomeClose, p.ScoredAt)
	return err
}

// ClaimClosedPaperPositionsForLearning marks up to limit closed paper positions that the learning
// statistics have not seen yet as consumed and returns them. Claiming first means a position is
// counted at most once even if the caller fails halfway.
func (s *Store) ClaimClosedPaperPositionsForLearning(ctx context.Context, limit int) ([]PaperPosition, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.Pool.Query(ctx,
		`WITH picked AS (
		     SELECT p.id FROM paper_positions p
		     LEFT JOIN learning_consumed_positions c ON c.position_id = p.id
		     WHERE p.status LIKE 'closed%' AND c.position_id IS NULL
		     ORDER BY p.closed_at NULLS LAST, p.id
		     LIMIT $1
		 ), claimed AS (
		     INSERT INTO learning_consumed_positions (position_id)
		     SELECT id FROM picked
		     ON CONFLICT DO NOTHING
		     RETURNING position_id
		 )
		 SELECT id, COALESCE(signal_id, 0), symbol, option_type, strike, expiry, entry_premium, lot_size, lots,
		        stop_loss, target, current_premium, unrealized_pnl, realized_pnl, status,
		        opened_at, closed_at, COALESCE(close_reason, ''), COALESCE(exit_premium, 0), last_tick_at, metadata
		 FROM paper_positions WHERE id IN (SELECT position_id FROM claimed)
		 ORDER BY closed_at NULLS LAST, id`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPaperPositions(rows)
}
