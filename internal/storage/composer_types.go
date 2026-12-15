package storage

import (
	"encoding/json"
	"time"
)

// GeneratedStrategy represents a config-driven virtual strategy in generated_strategies.
type GeneratedStrategy struct {
	ID           int             `json:"id"`
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	Spec         json.RawMessage `json:"spec"`
	ParentID     *int            `json:"parent_id,omitempty"`
	Status       string          `json:"status"` // paper, live, recommend_live, retired, disabled
	CreatedBy    string          `json:"created_by"`
	CreatedAt    time.Time       `json:"created_at"`
	PromotedAt   *time.Time      `json:"promoted_at,omitempty"`
	RetiredAt    *time.Time      `json:"retired_at,omitempty"`
	RetireReason string          `json:"retire_reason,omitempty"`
}

// StrategyEvaluation represents a single evaluation of a generated strategy against MarketState.
type StrategyEvaluation struct {
	ID          int64           `json:"id"`
	StrategyID  int             `json:"strategy_id"`
	Symbol      string          `json:"symbol"`
	MarketState json.RawMessage `json:"market_state"`
	Fired       bool            `json:"fired"`
	Direction   string          `json:"direction"`
	Confidence  float64         `json:"confidence"`
	EvaluatedAt time.Time       `json:"evaluated_at"`
}

// StrategyPerformance represents aggregated performance for a generated strategy in strategy_performance_log.
type StrategyPerformance struct {
	ID            int       `json:"id"`
	StrategyID    int       `json:"strategy_id"`
	StrategyName  string    `json:"strategy_name,omitempty"`
	Status        string    `json:"status,omitempty"`
	PeriodStart   time.Time `json:"period_start"`
	PeriodEnd     time.Time `json:"period_end"`
	Fires         int       `json:"fires"`
	PaperTrades   int       `json:"paper_trades"`
	Wins          int       `json:"wins"`
	Losses        int       `json:"losses"`
	TotalPnL      float64   `json:"total_pnl"`
	AvgPnL        float64   `json:"avg_pnl"`
	WinRate       float64   `json:"win_rate"`
	BaselineDelta float64   `json:"baseline_delta"`
	PValue        float64   `json:"p_value"`
	ComputedAt    time.Time `json:"computed_at"`
}
