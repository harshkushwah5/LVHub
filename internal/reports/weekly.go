package reports

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// WeeklyReportGenerator aggregates daily reports every Friday at 16:00 IST.
type WeeklyReportGenerator struct {
	store  *storage.Store
	tg     *clients.TelegramClient
	chatID string
	log    zerolog.Logger
}

// NewWeeklyGenerator constructs a WeeklyReportGenerator.
func NewWeeklyGenerator(store *storage.Store, tg *clients.TelegramClient, chatID string, log zerolog.Logger) *WeeklyReportGenerator {
	return &WeeklyReportGenerator{store: store, tg: tg, chatID: chatID, log: log}
}

// Generate aggregates the past 7 days into weekly_reports and notifies Telegram.
func (g *WeeklyReportGenerator) Generate(ctx context.Context) (map[string]any, error) {
	now := time.Now().UTC()
	weekStart := now.AddDate(0, 0, -6)
	var weeklyPnL float64
	stratPnL := make(map[string]float64)

	if g.store != nil {
		res, err := g.store.GetStrategyPerformance(ctx, 200)
		if err == nil {
			for _, r := range res {
				if r.TestedAt.After(weekStart) {
					weeklyPnL += r.PnL
					stratPnL[r.StrategyName] += r.PnL
				}
			}
		}
	}

	bestStrat, worstStrat := "", ""
	bestVal, worstVal := -math.MaxFloat64, math.MaxFloat64
	for s, p := range stratPnL {
		if p > bestVal {
			bestVal = p
			bestStrat = s
		}
		if p < worstVal {
			worstVal = p
			worstStrat = s
		}
	}

	summary := map[string]any{
		"week_start":     weekStart.Format("2006-01-02"),
		"week_end":       now.Format("2006-01-02"),
		"weekly_pnl":     math.Round(weeklyPnL*100) / 100,
		"best_strategy":  bestStrat,
		"worst_strategy": worstStrat,
		"strategies":     stratPnL,
	}

	if g.store != nil {
		if err := g.store.InsertWeeklyReport(ctx, weekStart, now, summary, weeklyPnL, bestStrat, worstStrat); err != nil {
			g.log.Warn().Err(err).Msg("insert weekly report failed")
		}
	}
	if g.tg != nil && g.chatID != "" {
		msg := fmt.Sprintf("Weekly Report (%s..%s): PnL=₹%.2f, Best=%s, Worst=%s", weekStart.Format("2006-01-02"), now.Format("2006-01-02"), weeklyPnL, bestStrat, worstStrat)
		if err := g.tg.SendMessage(ctx, g.chatID, msg); err != nil {
			g.log.Warn().Err(err).Msg("telegram send failed")
		}
	}
	return summary, nil
}
