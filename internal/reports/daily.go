package reports

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// DailyReportGenerator builds end-of-day trading & risk summaries at 15:45 IST.
type DailyReportGenerator struct {
	store     *storage.Store
	tg        *clients.TelegramClient
	chatID    string
	log       zerolog.Logger
	extra     func(ctx context.Context) []string
	paidCalls func(date time.Time) (tavily, openai int)
}

// SetExtraLines adds lines to the Telegram message (the agent scorecard). A failure there is the
// caller's to swallow; nil lines add nothing.
func (g *DailyReportGenerator) SetExtraLines(f func(ctx context.Context) []string) { g.extra = f }

// SetPaidAPICounts attaches a callback returning that day's outbound Tavily and OpenAI call counts.
func (g *DailyReportGenerator) SetPaidAPICounts(f func(date time.Time) (tavily, openai int)) {
	g.paidCalls = f
}

// NewDailyGenerator constructs a DailyReportGenerator.
func NewDailyGenerator(store *storage.Store, tg *clients.TelegramClient, chatID string, log zerolog.Logger) *DailyReportGenerator {
	return &DailyReportGenerator{store: store, tg: tg, chatID: chatID, log: log}
}

// Generate aggregates today's strategy_results & risk_state, stores in daily_reports, and notifies Telegram.
func (g *DailyReportGenerator) Generate(ctx context.Context, date time.Time) (map[string]any, error) {
	var totalTrades, wins, losses int
	var grossPnL, bestTrade, worstTrade float64
	stratBreakdown := make(map[string]float64)
	symBreakdown := make(map[string]float64)
	var tradesData []any

	if g.store != nil {
		rows, err := g.store.GetStrategyPerformance(ctx, 100)
		if err == nil {
			for _, r := range rows {
				if r.TestedAt.Format("2006-01-02") != date.Format("2006-01-02") {
					continue
				}
				totalTrades++
				grossPnL += r.PnL
				if r.PnL > 0 {
					wins++
				} else if r.PnL < 0 {
					losses++
				}
				if totalTrades == 1 || r.PnL > bestTrade {
					bestTrade = r.PnL
				}
				if totalTrades == 1 || r.PnL < worstTrade {
					worstTrade = r.PnL
				}
				stratBreakdown[r.StrategyName] += r.PnL
				symBreakdown[r.Symbol] += r.PnL
				tradesData = append(tradesData, r)
			}
		}
	}

	winRate := 0.0
	if totalTrades > 0 {
		winRate = math.Round((float64(wins)/float64(totalTrades))*10000) / 100
	}
	netPnL := math.Round((grossPnL-float64(totalTrades)*20.0)*100) / 100

	summary := map[string]any{
		"date":               date.Format("2006-01-02"),
		"total_trades":       totalTrades,
		"wins":               wins,
		"losses":             losses,
		"win_rate":           winRate,
		"gross_pnl":          math.Round(grossPnL*100) / 100,
		"net_pnl":            netPnL,
		"best_trade":         bestTrade,
		"worst_trade":        worstTrade,
		"strategy_breakdown": stratBreakdown,
		"symbol_breakdown":   symBreakdown,
	}

	if g.store != nil {
		if rs, err := g.store.GetRiskState(ctx, date); err == nil && rs != nil {
			summary["risk_state"] = rs
		}
		if err := g.store.InsertDailyReport(ctx, date, summary, tradesData, netPnL); err != nil {
			g.log.Warn().Err(err).Msg("insert daily report failed")
		}
	}

	if g.tg != nil && g.chatID != "" {
		msg := fmt.Sprintf("Daily Report (%s): Trades=%d, WinRate=%.1f%%, NetPnL=₹%.2f", date.Format("2006-01-02"), totalTrades, winRate, netPnL)
		if g.paidCalls != nil {
			tavilyCount, openaiCount := g.paidCalls(date)
			msg += fmt.Sprintf("\nPaid API calls: Tavily=%d, OpenAI=%d", tavilyCount, openaiCount)
		}
		if g.extra != nil {
			if lines := g.extra(ctx); len(lines) > 0 {
				msg += "\nAgent scorecard, 30-minute NIFTY calls (last 30 days):\n" + strings.Join(lines, "\n")
			}
		}
		if err := g.tg.SendMessage(ctx, g.chatID, msg); err != nil {
			g.log.Warn().Err(err).Msg("telegram send failed")
		}
	}
	return summary, nil
}
