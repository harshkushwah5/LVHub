package storage

import (
	"context"
	"encoding/json"
	"time"
)

// LVTradeOutbound represents a tracked outbound signal in lvtrade_outbound.
type LVTradeOutbound struct {
	ID                    int        `json:"id"`
	LVHubSignalID         int        `json:"lvhub_signal_id"`
	SourceOptionsSignalID int        `json:"source_options_signal_id,omitempty"`
	SourcePaperPositionID int        `json:"source_paper_position_id,omitempty"`
	Symbol                string     `json:"symbol"`
	Direction             string     `json:"direction"`
	Strategy              string     `json:"strategy"`
	EntryPrice            float64    `json:"entry_price"`
	StopLoss              float64    `json:"stop_loss"`
	Target                float64    `json:"target"`
	Confidence            float64    `json:"confidence"`
	LotsSent              int        `json:"lots_sent"`
	SentAt                time.Time  `json:"sent_at"`
	Status                string     `json:"status"`
	LVTradeOrderID        string     `json:"lvtrade_order_id,omitempty"`
	LastUpdateAt          *time.Time `json:"last_update_at,omitempty"`
	ErrorMessage          string     `json:"error_message,omitempty"`
}

// LVTradeCallbackRow represents a raw inbound callback in lvtrade_callbacks.
type LVTradeCallbackRow struct {
	ID             int64           `json:"id"`
	LVHubSignalID  int             `json:"lvhub_signal_id"`
	CallbackType   string          `json:"callback_type"`
	Payload        json.RawMessage `json:"payload"`
	IdempotencyKey string          `json:"idempotency_key"`
	ReceivedAt     time.Time       `json:"received_at"`
	Applied        bool            `json:"applied"`
	ApplyError     string          `json:"apply_error,omitempty"`
}

// InsertOutboundSignal inserts a row into lvtrade_outbound and returns its stable lvhub_signal_id.
func (s *Store) InsertOutboundSignal(ctx context.Context, out LVTradeOutbound) (int, error) {
	if out.LotsSent <= 0 {
		out.LotsSent = 1
	}
	var srcOptID, srcPaperID *int
	if out.SourceOptionsSignalID > 0 {
		srcOptID = &out.SourceOptionsSignalID
	}
	if out.SourcePaperPositionID > 0 {
		srcPaperID = &out.SourcePaperPositionID
	}
	var sigID int
	err := s.Pool.QueryRow(
		ctx,
		`WITH next_id AS (
			SELECT COALESCE(MAX(lvhub_signal_id), 0) + 1 AS nid FROM lvtrade_outbound
		)
		INSERT INTO lvtrade_outbound
		 (lvhub_signal_id, source_options_signal_id, source_paper_position_id, symbol, direction, strategy, entry_price, stop_loss, target, confidence, lots_sent, status)
		 SELECT nid, $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'sent' FROM next_id
		 RETURNING lvhub_signal_id`,
		srcOptID, srcPaperID, out.Symbol, out.Direction, out.Strategy,
		out.EntryPrice, out.StopLoss, out.Target, out.Confidence, out.LotsSent,
	).Scan(&sigID)
	return sigID, err
}

// UpdateOutboundStatus updates status, optional lvtrade_order_id, and error_message.
func (s *Store) UpdateOutboundStatus(ctx context.Context, lvhubSignalID int, status, orderID, errMsg string) error {
	_, err := s.Pool.Exec(
		ctx,
		`UPDATE lvtrade_outbound
		 SET status = $1,
		     lvtrade_order_id = COALESCE(NULLIF($2, ''), lvtrade_order_id),
		     error_message = NULLIF($3, ''),
		     last_update_at = NOW()
		 WHERE lvhub_signal_id = $4`,
		status, orderID, errMsg, lvhubSignalID,
	)
	return err
}

// GetOutboundByLVHubID returns the outbound signal matching lvhubSignalID.
func (s *Store) GetOutboundByLVHubID(ctx context.Context, lvhubSignalID int) (*LVTradeOutbound, error) {
	var o LVTradeOutbound
	err := s.Pool.QueryRow(
		ctx,
		`SELECT id, lvhub_signal_id, COALESCE(source_options_signal_id, 0), COALESCE(source_paper_position_id, 0),
		        symbol, direction, COALESCE(strategy, ''), COALESCE(entry_price, 0), COALESCE(stop_loss, 0),
		        COALESCE(target, 0), COALESCE(confidence, 0), lots_sent, sent_at, status,
		        COALESCE(lvtrade_order_id, ''), last_update_at, COALESCE(error_message, '')
		 FROM lvtrade_outbound WHERE lvhub_signal_id = $1`,
		lvhubSignalID,
	).Scan(
		&o.ID, &o.LVHubSignalID, &o.SourceOptionsSignalID, &o.SourcePaperPositionID,
		&o.Symbol, &o.Direction, &o.Strategy, &o.EntryPrice, &o.StopLoss,
		&o.Target, &o.Confidence, &o.LotsSent, &o.SentAt, &o.Status,
		&o.LVTradeOrderID, &o.LastUpdateAt, &o.ErrorMessage,
	)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// GetOutboundSince returns outbound signals since `since`.
func (s *Store) GetOutboundSince(ctx context.Context, since time.Time) ([]LVTradeOutbound, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, lvhub_signal_id, COALESCE(source_options_signal_id, 0), COALESCE(source_paper_position_id, 0),
		        symbol, direction, COALESCE(strategy, ''), COALESCE(entry_price, 0), COALESCE(stop_loss, 0),
		        COALESCE(target, 0), COALESCE(confidence, 0), lots_sent, sent_at, status,
		        COALESCE(lvtrade_order_id, ''), last_update_at, COALESCE(error_message, '')
		 FROM lvtrade_outbound WHERE sent_at >= $1 ORDER BY sent_at DESC LIMIT 100`,
		since,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LVTradeOutbound
	for rows.Next() {
		var o LVTradeOutbound
		if err := rows.Scan(
			&o.ID, &o.LVHubSignalID, &o.SourceOptionsSignalID, &o.SourcePaperPositionID,
			&o.Symbol, &o.Direction, &o.Strategy, &o.EntryPrice, &o.StopLoss,
			&o.Target, &o.Confidence, &o.LotsSent, &o.SentAt, &o.Status,
			&o.LVTradeOrderID, &o.LastUpdateAt, &o.ErrorMessage,
		); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// StoreCallback inserts a raw callback idempotently; returns (callback_id, is_new, err).
func (s *Store) StoreCallback(ctx context.Context, lvhubSignalID int, cbType string, payload []byte, idemKey string) (int64, bool, error) {
	var id int64
	err := s.Pool.QueryRow(
		ctx,
		`INSERT INTO lvtrade_callbacks (lvhub_signal_id, callback_type, payload, idempotency_key)
		 VALUES ($1, $2, $3, $4)
		 ON CONFLICT (idempotency_key) DO NOTHING
		 RETURNING id`,
		lvhubSignalID, cbType, payload, idemKey,
	).Scan(&id)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return 0, false, nil
		}
		return 0, false, err
	}
	return id, true, nil
}

// MarkCallbackApplied marks cbID as applied.
func (s *Store) MarkCallbackApplied(ctx context.Context, cbID int64) error {
	_, err := s.Pool.Exec(ctx, `UPDATE lvtrade_callbacks SET applied = TRUE, apply_error = NULL WHERE id = $1`, cbID)
	return err
}

// MarkCallbackApplyError records an apply error on cbID.
func (s *Store) MarkCallbackApplyError(ctx context.Context, cbID int64, errMsg string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE lvtrade_callbacks SET applied = FALSE, apply_error = $1 WHERE id = $2`, errMsg, cbID)
	return err
}

// GetCallbacksSince returns inbound callbacks since `since`.
func (s *Store) GetCallbacksSince(ctx context.Context, since time.Time) ([]LVTradeCallbackRow, error) {
	rows, err := s.Pool.Query(
		ctx,
		`SELECT id, COALESCE(lvhub_signal_id, 0), callback_type, payload, COALESCE(idempotency_key, ''), received_at, applied, COALESCE(apply_error, '')
		 FROM lvtrade_callbacks WHERE received_at >= $1 ORDER BY received_at DESC LIMIT 100`,
		since,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LVTradeCallbackRow
	for rows.Next() {
		var r LVTradeCallbackRow
		if err := rows.Scan(&r.ID, &r.LVHubSignalID, &r.CallbackType, &r.Payload, &r.IdempotencyKey, &r.ReceivedAt, &r.Applied, &r.ApplyError); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ClosePaperPositionWithReality closes a paper position with real LVTrade P&L and marks it closed_by_lvtrade.
func (s *Store) ClosePaperPositionWithReality(ctx context.Context, positionID int, exitPremium, realizedPnL float64, reason string, closedAt time.Time) error {
	if closedAt.IsZero() {
		closedAt = time.Now().UTC()
	}
	_, err := s.Pool.Exec(
		ctx,
		`UPDATE paper_positions
		 SET exit_premium = $1, current_premium = $1, realized_pnl = $2, unrealized_pnl = 0,
		     status = 'closed_by_lvtrade', close_reason = $3, closed_at = $4
		 WHERE id = $5`,
		exitPremium, realizedPnL, reason, closedAt, positionID,
	)
	return err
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
