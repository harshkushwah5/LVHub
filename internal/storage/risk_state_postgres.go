package storage

import (
	"context"
	"time"
)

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

// UpdateRiskStateWithTrade updates today's risk_state row with a realized trade P&L.
func (s *Store) UpdateRiskStateWithTrade(ctx context.Context, tradeTime time.Time, pnl float64) error {
	if tradeTime.IsZero() {
		tradeTime = time.Now().UTC()
	}
	winInc := 0
	if pnl > 0 {
		winInc = 1
	}
	_, err := s.Pool.Exec(
		ctx,
		`UPDATE risk_state
		 SET current_capital = current_capital + $1,
		     peak_capital = GREATEST(peak_capital, current_capital + $1),
		     trades_count = trades_count + 1,
		     wins_count = wins_count + $2,
		     updated_at = NOW()
		 WHERE date = $3::date`,
		pnl, winInc, tradeTime.Format("2006-01-02"),
	)
	return err
}
