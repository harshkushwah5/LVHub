package bot

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// cmdPaperOpen answers /paper_open.
func (b *Bot) cmdPaperOpen(ctx context.Context, chatID int64, parts []string) string {
	var positions []storage.PaperPosition
	if b.paperTrader != nil {
		positions = b.paperTrader.GetOpenPositions()
	} else if b.store != nil {
		var positionsErr error
		positions, positionsErr = b.store.GetOpenPaperPositions(ctx)
		if positionsErr != nil {
			log.Warn().Err(positionsErr).Msg("get open paper positions failed")
		}
	}
	if len(positions) == 0 {
		return "No open paper positions."
	}
	var sb strings.Builder
	sb.WriteString("Open Paper Positions:\n")
	for _, p := range positions {
		sb.WriteString(fmt.Sprintf("- #%d %s %s %.0f entry=%.2f curr=%.2f uPnL=₹%.2f\n",
			p.ID, p.Symbol, p.OptionType, p.Strike, p.EntryPremium, p.CurrentPremium, p.UnrealizedPnL))
	}
	return sb.String()
}

// cmdPaperHistory answers /paper_history.
func (b *Bot) cmdPaperHistory(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Paper history unavailable"
	}
	days := 7
	if len(parts) >= 2 {
		if d, err := strconv.Atoi(parts[1]); err == nil && d > 0 {
			days = d
		}
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	positions, err := b.store.GetPaperPositionsSince(ctx, since)
	if err != nil {
		return "Failed fetching paper history: " + err.Error()
	}
	var sb strings.Builder
	closedCount := 0
	for _, p := range positions {
		if p.Status == "open" {
			continue
		}
		closedCount++
		sb.WriteString(fmt.Sprintf("- #%d %s %s %.0f PnL=₹%.2f (%s: %s)\n",
			p.ID, p.Symbol, p.OptionType, p.Strike, p.RealizedPnL, p.Status, p.CloseReason))
	}
	if closedCount == 0 {
		return fmt.Sprintf("No closed paper positions in last %dd.", days)
	}
	return fmt.Sprintf("Closed Paper Positions (%dd):\n%s", days, sb.String())
}

// cmdPaperPnl answers /paper_pnl.
func (b *Bot) cmdPaperPnl(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Paper P&L unavailable"
	}
	period := "today"
	if len(parts) >= 2 {
		period = strings.ToLower(parts[1])
	}
	now := time.Now().UTC()
	var since time.Time
	switch period {
	case "week":
		since = now.AddDate(0, 0, -7)
	case "month":
		since = now.AddDate(0, 0, -30)
	default:
		period = "today"
		since = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	}
	positions, err := b.store.GetPaperPositionsSince(ctx, since)
	if err != nil {
		return "Failed fetching paper P&L: " + err.Error()
	}
	var realized, unrealized float64
	var closed, open int
	for _, p := range positions {
		if p.Status == "open" {
			open++
			unrealized += p.UnrealizedPnL
		} else {
			closed++
			realized += p.RealizedPnL
		}
	}
	return fmt.Sprintf("Paper P&L (%s): realized=₹%.2f (%d closed), unrealized=₹%.2f (%d open), net=₹%.2f",
		period, realized, closed, unrealized, open, realized+unrealized)
}

// cmdPaperClose answers /paper_close.
func (b *Bot) cmdPaperClose(ctx context.Context, chatID int64, parts []string) string {
	if len(parts) < 2 {
		return "Usage: /paper_close <id>"
	}
	id, err := strconv.Atoi(parts[1])
	if err != nil || id <= 0 {
		return "Invalid position ID"
	}
	if b.paperTrader == nil {
		return "Paper trader unavailable"
	}
	if err := b.paperTrader.ManualClose(ctx, id, 0); err != nil {
		return "Failed closing paper position: " + err.Error()
	}
	return fmt.Sprintf("Closed paper position #%d", id)
}
