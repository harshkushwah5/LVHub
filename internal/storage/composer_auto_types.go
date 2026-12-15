package storage

import (
	"encoding/json"
	"time"
)

// ComposerGeneration records a genetic algorithm generation run.
type ComposerGeneration struct {
	ID                      int                    `json:"id"`
	RunAt                   time.Time              `json:"run_at"`
	Trigger                 string                 `json:"trigger"`
	ParentsConsidered       int                    `json:"parents_considered"`
	ChildrenCreated         int                    `json:"children_created"`
	ChildrenRejectedDup     int                    `json:"children_rejected_dup"`
	ChildrenRejectedInvalid int                    `json:"children_rejected_invalid"`
	Summary                 map[string]interface{} `json:"summary"`
}

// StrategyAttribution records daily per-strategy P&L and trade attribution.
type StrategyAttribution struct {
	ID                int64     `json:"id"`
	StrategyID        int       `json:"strategy_id"`
	StrategyName      string    `json:"strategy_name,omitempty"`
	Date              time.Time `json:"date"`
	ContributedPnL    float64   `json:"contributed_pnl"`
	ContributedTrades int       `json:"contributed_trades"`
	FiredWithoutTrade int       `json:"fired_without_trade"`
}

// OverfitAlert records an overfitting detection event.
type OverfitAlert struct {
	ID            int       `json:"id"`
	StrategyID    int       `json:"strategy_id"`
	DetectedAt    time.Time `json:"detected_at"`
	TrainWinRate  float64   `json:"train_win_rate"`
	RecentWinRate float64   `json:"recent_win_rate"`
	DivergencePct float64   `json:"divergence_pct"`
	ActionTaken   string    `json:"action_taken"`
}

// ComposerControls stores the operator pause/auto-promote switches.
type ComposerControls struct {
	AutoGenerationEnabled bool       `json:"auto_generation_enabled"`
	AutoPromotionEnabled  bool       `json:"auto_promotion_enabled"`
	PausedAt              *time.Time `json:"paused_at,omitempty"`
	PausedReason          string     `json:"paused_reason,omitempty"`
	UpdatedBy             string     `json:"updated_by,omitempty"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

// StrategyTradeOutcome holds a closed trade outcome for a strategy.
type StrategyTradeOutcome struct {
	PositionID int
	PnL        float64
	ClosedAt   time.Time
}

// RawSpecBytes helper
var _ = json.RawMessage{}
