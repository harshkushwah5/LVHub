package storage

import "time"

// OptionsSnapshot aliases OptionsSnapshotRow for Week 4 enriched options chain snapshots.
type OptionsSnapshot = OptionsSnapshotRow

// OptionsSignal represents an actionable or WAIT signal in options_signals.
type OptionsSignal struct {
	ID         int                    `json:"id"`
	Symbol     string                 `json:"symbol"`
	Direction  string                 `json:"direction"`  // CE, PE, WAIT
	Confidence float64                `json:"confidence"` // 0 to 100
	Strike     float64                `json:"strike"`
	Expiry     time.Time              `json:"expiry"`
	Premium    float64                `json:"premium"`
	LotSize    int                    `json:"lot_size"`
	StopLoss   float64                `json:"stop_loss"`
	Reason     string                 `json:"reason"`
	Context    map[string]interface{} `json:"context"`
	CreatedAt  time.Time              `json:"created_at"`
}

// OptionsTrade represents a tracked options trade in options_trades.
type OptionsTrade struct {
	ID           int       `json:"id"`
	SignalID     int       `json:"signal_id"`
	Symbol       string    `json:"symbol"`
	Direction    string    `json:"direction"` // CE or PE
	Strike       float64   `json:"strike"`
	Expiry       time.Time `json:"expiry"`
	EntryPremium float64   `json:"entry_premium"`
	ExitPremium  float64   `json:"exit_premium"`
	LotSize      int       `json:"lot_size"`
	Lots         int       `json:"lots"`
	PnL          float64   `json:"pnl"`
	EntryTime    time.Time `json:"entry_time"`
	ExitTime     time.Time `json:"exit_time"`
	Status       string    `json:"status"` // open, closed, cancelled
	CreatedAt    time.Time `json:"created_at"`
}

// OptionsPerformance represents aggregated options metrics in options_performance.
type OptionsPerformance struct {
	ID          int       `json:"id"`
	Symbol      string    `json:"symbol"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`
	TotalTrades int       `json:"total_trades"`
	Wins        int       `json:"wins"`
	Losses      int       `json:"losses"`
	TotalPnL    float64   `json:"total_pnl"`
	AvgPnL      float64   `json:"avg_pnl"`
	MaxWin      float64   `json:"max_win"`
	MaxLoss     float64   `json:"max_loss"`
	WinRate     float64   `json:"win_rate"`
	UpdatedAt   time.Time `json:"updated_at"`
}
