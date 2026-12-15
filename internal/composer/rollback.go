package composer

import (
	"context"
	"fmt"
	"sync"

	"github.com/rs/zerolog"
)

// RollbackMonitor demotes a live strategy back to paper after maxLosses consecutive losses.
type RollbackMonitor struct {
	store     AutoStorer
	tg        TelegramSender
	chatID    string
	maxLosses int
	log       zerolog.Logger

	mu      sync.Mutex
	streaks map[int]int
}

// NewRollbackMonitor constructs a RollbackMonitor (default maxLosses = 3).
func NewRollbackMonitor(store AutoStorer, tg TelegramSender, chatID string, maxLosses int, log zerolog.Logger) *RollbackMonitor {
	if maxLosses <= 0 {
		maxLosses = 3
	}
	return &RollbackMonitor{
		store:     store,
		tg:        tg,
		chatID:    chatID,
		maxLosses: maxLosses,
		log:       log,
		streaks:   make(map[int]int),
	}
}

// OnTradeClosed updates the consecutive-loss streak for strategyID and auto-demotes if >= maxLosses.
func (r *RollbackMonitor) OnTradeClosed(ctx context.Context, strategyID int, pnl float64) {
	if strategyID <= 0 {
		return
	}
	r.mu.Lock()
	if pnl >= 0 {
		r.streaks[strategyID] = 0
		r.mu.Unlock()
		return
	}
	r.streaks[strategyID]++
	streak := r.streaks[strategyID]
	r.mu.Unlock()

	if streak >= r.maxLosses {
		strat, err := r.store.GetStrategyByID(ctx, strategyID)
		if err == nil && strat != nil && strat.Status == "live" {
			_ = r.store.UpdateStrategyStatus(ctx, strategyID, "paper",
				fmt.Sprintf("auto-rollback: %d consecutive losses after live promotion", streak))
			if r.tg != nil && r.chatID != "" {
				msg := fmt.Sprintf("Auto-rollback: Strategy %s (#%d) demoted to paper after %d consecutive losses.",
					strat.Name, strategyID, streak)
				_ = r.tg.SendMessage(ctx, r.chatID, msg)
			}
			r.log.Warn().Int("strategy_id", strategyID).Int("streak", streak).Msg("strategy auto-reverted to paper")
		}
	}
}
