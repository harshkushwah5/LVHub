package storage

import "time"

// PaperPosition represents an internal simulated options position in paper_positions.
type PaperPosition struct {
	ID             int                    `json:"id"`
	SignalID       int                    `json:"signal_id"`
	Symbol         string                 `json:"symbol"`
	OptionType     string                 `json:"option_type"` // CE or PE
	Strike         float64                `json:"strike"`
	Expiry         time.Time              `json:"expiry"`
	EntryPremium   float64                `json:"entry_premium"`
	LotSize        int                    `json:"lot_size"`
	Lots           int                    `json:"lots"`
	StopLoss       float64                `json:"stop_loss"`
	Target         float64                `json:"target"`
	CurrentPremium float64                `json:"current_premium"`
	UnrealizedPnL  float64                `json:"unrealized_pnl"`
	RealizedPnL    float64                `json:"realized_pnl"`
	Status         string                 `json:"status"`
	OpenedAt       time.Time              `json:"opened_at"`
	ClosedAt       *time.Time             `json:"closed_at,omitempty"`
	CloseReason    string                 `json:"close_reason,omitempty"`
	ExitPremium    float64                `json:"exit_premium,omitempty"`
	LastTickAt     *time.Time             `json:"last_tick_at,omitempty"`
	Metadata       map[string]interface{} `json:"metadata"`
}

// PaperPositionTick represents a tick snapshot for a paper position in paper_position_ticks.
type PaperPositionTick struct {
	ID             int64     `json:"id"`
	PositionID     int       `json:"position_id"`
	Premium        float64   `json:"premium"`
	UnderlyingSpot float64   `json:"underlying_spot"`
	IV             float64   `json:"iv"`
	PnL            float64   `json:"pnl"`
	TickAt         time.Time `json:"tick_at"`
}
