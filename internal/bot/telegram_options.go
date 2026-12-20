package bot

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// cmdOptionsSignals answers /options_signals.
func (b *Bot) cmdOptionsSignals(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Options signals unavailable"
	}
	sym := ""
	if len(parts) >= 2 {
		sym = strings.ToUpper(parts[1])
	}
	sigs, err := b.store.GetRecentOptionsSignals(ctx, sym, 5)
	if err != nil || len(sigs) == 0 {
		return "No recent options signals."
	}
	var sb strings.Builder
	sb.WriteString("Recent Options Signals:\n")
	for _, s := range sigs {
		sb.WriteString(fmt.Sprintf("- %s %s %.0f (conf=%.1f%%, prem=%.2f, sl=%.2f): %s\n", s.Symbol, s.Direction, s.Strike, s.Confidence, s.Premium, s.StopLoss, s.Reason))
	}
	return sb.String()
}

// cmdOptionsTrades answers /options_trades.
func (b *Bot) cmdOptionsTrades(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Options trades unavailable"
	}
	sym := ""
	if len(parts) >= 2 {
		sym = strings.ToUpper(parts[1])
	}
	trades, err := b.store.GetOpenOptionsTrades(ctx, sym)
	if err != nil || len(trades) == 0 {
		return "No open options trades."
	}
	var sb strings.Builder
	sb.WriteString("Open Options Trades:\n")
	for _, t := range trades {
		sb.WriteString(fmt.Sprintf("- #%d %s %s %.0f (lots=%d, entry=%.2f)\n", t.ID, t.Symbol, t.Direction, t.Strike, t.Lots, t.EntryPremium))
	}
	return sb.String()
}

// cmdOptionsPerf answers /options_perf.
func (b *Bot) cmdOptionsPerf(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Options performance unavailable"
	}
	sym := "NIFTY"
	if len(parts) >= 2 {
		sym = strings.ToUpper(parts[1])
	}
	days := 30
	if len(parts) >= 3 {
		if d, err := strconv.Atoi(parts[2]); err == nil && d > 0 {
			days = d
		}
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	perf, err := b.store.GetOptionsPerformance(ctx, sym, since)
	if err != nil || perf == nil {
		return fmt.Sprintf("No options performance data for %s in last %dd.", sym, days)
	}
	return fmt.Sprintf("Options Perf (%s, %dd): trades=%d, wins=%d, losses=%d, winRate=%.1f%%, totalPnL=₹%.2f, avgPnL=₹%.2f",
		perf.Symbol, days, perf.TotalTrades, perf.Wins, perf.Losses, perf.WinRate*100, perf.TotalPnL, perf.AvgPnL)
}
