package composer

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/audit"
)

// TelegramSender abstracts TelegramClient.SendMessage for testing.
type TelegramSender interface {
	SendMessage(ctx context.Context, chatID, text string) error
}

type promoteConfirm struct {
	code      string
	expiresAt time.Time
}

// AutoPromoter checks strict auto-promotion criteria (200+ trades, >=10% edge, p<0.01)
// and requires one-time Telegram code confirmation before promoting to live.
type AutoPromoter struct {
	store    AutoStorer
	tg       TelegramSender
	chatID   string
	controls ControlsReader
	audit    *audit.Logger
	log      zerolog.Logger

	mu       sync.Mutex
	requests map[int]promoteConfirm
}

// NewAutoPromoter constructs an AutoPromoter.
func NewAutoPromoter(store AutoStorer, tg TelegramSender, chatID string, controls ControlsReader, al *audit.Logger, log zerolog.Logger) *AutoPromoter {
	return &AutoPromoter{
		store:    store,
		tg:       tg,
		chatID:   chatID,
		controls: controls,
		audit:    al,
		log:      log,
		requests: make(map[int]promoteConfirm),
	}
}

// Review runs daily at 16:15 IST when auto_promotion_enabled is true.
func (p *AutoPromoter) Review(ctx context.Context) error {
	ctrls, err := p.controls.GetControls(ctx)
	if err != nil || !ctrls.AutoPromotionEnabled {
		return nil
	}

	end := time.Now().UTC()
	start := end.AddDate(0, 0, -30)
	strategies, err := p.store.GetStrategiesByStatus(ctx, "paper")
	if err != nil {
		return err
	}

	for _, strat := range strategies {
		perf, err := p.store.ComputeAndStorePerformance(ctx, strat.ID, start, end)
		if err != nil || perf == nil {
			continue
		}
		if perf.PaperTrades < 200 || perf.BaselineDelta < 0.10 || perf.PValue >= 0.01 {
			continue
		}

		n, _ := rand.Int(rand.Reader, big.NewInt(900000)) // crypto/rand does not fail since Go 1.24
		code := fmt.Sprintf("%06d", n.Int64()+100000)
		p.mu.Lock()
		p.requests[strat.ID] = promoteConfirm{code: code, expiresAt: time.Now().UTC().Add(time.Hour)}
		p.mu.Unlock()

		if p.tg != nil && p.chatID != "" {
			msg := fmt.Sprintf(
				"Auto-promote candidate: %s (#%d)\nEdge: +%.1f%% | Trades: %d | Win rate: %.1f%% | p=%.4f\nReply with: /confirm_promote %d %s (expires in 1 hour)",
				strat.Name, strat.ID, perf.BaselineDelta*100, perf.PaperTrades, perf.WinRate*100, perf.PValue, strat.ID, code,
			)
			if err := p.tg.SendMessage(ctx, p.chatID, msg); err != nil {
				p.log.Warn().Err(err).Msg("telegram send failed")
			}
		}
	}
	return nil
}

// ConfirmPromote validates the one-time Telegram confirmation code and promotes strategyID to live.
func (p *AutoPromoter) ConfirmPromote(ctx context.Context, strategyID int, code, actorEmail string) error {
	p.mu.Lock()
	req, ok := p.requests[strategyID]
	if ok {
		delete(p.requests, strategyID)
	}
	p.mu.Unlock()

	if !ok || time.Now().UTC().After(req.expiresAt) || req.code != code {
		return fmt.Errorf("invalid or expired confirmation code")
	}
	err := p.store.UpdateStrategyStatus(ctx, strategyID, "live", fmt.Sprintf("auto-promoted, confirmed by %s", actorEmail))
	if err == nil && p.audit != nil {
		p.audit.Record(ctx, "strategy_auto_promoted", "composer:"+actorEmail, fmt.Sprintf("strategy_id=%d", strategyID), nil, "ok")
	}
	return err
}
