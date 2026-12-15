package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// Bot handles Telegram long-polling commands (/status, /signals, /pnl, /options <symbol>).
type Bot struct {
	client *clients.TelegramClient
	store  *storage.Store
	chatID string
}

// NewBot creates a Telegram Bot.
func NewBot(client *clients.TelegramClient, store *storage.Store, chatID string) *Bot {
	return &Bot{client: client, store: store, chatID: chatID}
}

// Start runs long polling for updates until ctx is cancelled.
func (b *Bot) Start(ctx context.Context) {
	if b.client == nil {
		<-ctx.Done()
		return
	}
	var offset int64
	for {
		if ctx.Err() != nil {
			return
		}
		updates, err := b.client.GetUpdates(ctx, offset)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
				continue
			}
		}
		for _, upd := range updates {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			if upd.Message == nil || !strings.HasPrefix(upd.Message.Text, "/") {
				continue
			}
			reply := b.HandleCommand(ctx, upd.Message.Text)
			targetChat := fmt.Sprintf("%d", upd.Message.Chat.ID)
			_ = b.client.SendMessage(ctx, targetChat, reply)
		}
	}
}

// HandleCommand processes /status, /signals, /pnl, and /options <symbol>.
func (b *Bot) HandleCommand(ctx context.Context, text string) string {
	parts := strings.Fields(strings.TrimSpace(text))
	if len(parts) == 0 {
		return "Commands: /status, /signals, /pnl, /options <symbol>"
	}
	cmd := strings.ToLower(strings.TrimPrefix(parts[0], "/"))

	switch cmd {
	case "status":
		if b.store == nil {
			return "LVHub status: store unavailable"
		}
		reps, err := b.store.GetLatestReports(ctx, 4)
		if err != nil || len(reps) == 0 {
			return "No research reports recorded yet."
		}
		var sb strings.Builder
		sb.WriteString("Latest LVHub Reports:\n")
		for _, r := range reps {
			sb.WriteString(fmt.Sprintf("- %s (%s %s): conf=%.2f\n", r.AgentName, r.ReportType, r.Symbol, r.Confidence))
		}
		return sb.String()

	case "signals":
		if b.store == nil {
			return "Signals unavailable"
		}
		sigs, err := b.store.GetActiveSignals(ctx, 5)
		if err != nil || len(sigs) == 0 {
			return "No active signals."
		}
		var sb strings.Builder
		sb.WriteString("Active Signals:\n")
		for _, s := range sigs {
			sb.WriteString(fmt.Sprintf("- %s %s %s (strength=%.2f)\n", s.Symbol, s.SignalType, s.Direction, s.Strength))
		}
		return sb.String()

	case "pnl":
		if b.store == nil {
			return "PnL unavailable"
		}
		pnl, err := b.store.GetDailyPnL(ctx)
		if err != nil {
			return "Error fetching daily PnL: " + err.Error()
		}
		return fmt.Sprintf("Daily Realized PnL: ₹%.2f", pnl)

	case "options":
		sym := "NIFTY"
		if len(parts) >= 2 {
			sym = strings.ToUpper(parts[1])
		}
		if b.store == nil {
			return "Options snapshot unavailable"
		}
		snaps, err := b.store.GetLatestOptionsSnapshot(ctx, sym)
		if err != nil || len(snaps) == 0 {
			return fmt.Sprintf("No options snapshot found for %s", sym)
		}
		return fmt.Sprintf("Options %s: %d strikes captured (latest at %s)", sym, len(snaps), snaps[0].CapturedAt.Format("15:04 UTC"))

	default:
		return "Commands: /status, /signals, /pnl, /options <symbol>"
	}
}
