package bot

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/learning"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/harshkushwah5/LVHub/internal/watchlist"
)

// Bot handles Telegram long-polling commands (/status, /signals, /pnl, /options, /learn, /sectors, /breadth, /backtest, /watch).
type Bot struct {
	client     *clients.TelegramClient
	store      *storage.Store
	chatID     string
	tracker    *learning.PatternTracker
	wl         *watchlist.WatchlistManager
	backtestFn func(ctx context.Context, strategy string) string
}

// NewBot creates a Telegram Bot.
func NewBot(client *clients.TelegramClient, store *storage.Store, chatID string) *Bot {
	var tr *learning.PatternTracker
	var wm *watchlist.WatchlistManager
	if store != nil {
		tr = learning.NewPatternTracker(store, zerolog.Nop())
		wm = watchlist.NewWatchlistManager(store, zerolog.Nop())
	}
	return &Bot{client: client, store: store, chatID: chatID, tracker: tr, wl: wm}
}

// SetBacktestRunner attaches a callback for /backtest <strategy>.
func (b *Bot) SetBacktestRunner(fn func(ctx context.Context, strategy string) string) {
	b.backtestFn = fn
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

// HandleCommand processes Week 1 + Week 2 Telegram commands.
func (b *Bot) HandleCommand(ctx context.Context, text string) string {
	parts := strings.Fields(strings.TrimSpace(text))
	if len(parts) == 0 {
		return "Commands: /status, /signals, /pnl, /options <symbol>, /learn, /sectors, /breadth, /backtest <strategy>, /watch list|add|remove"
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

	case "learn":
		if b.tracker == nil || b.store == nil {
			return "Learning data unavailable"
		}
		pats, _ := b.tracker.GetTopPatterns(ctx, 5)
		abTests, _ := b.store.GetRunningTests(ctx)
		top := "none"
		if len(pats) > 0 {
			top = fmt.Sprintf("%s (win=%.1f%%, n=%d)", pats[0].PatternType, pats[0].WinRate, pats[0].SampleCount)
		}
		return fmt.Sprintf("Learning Summary:\nTop Pattern: %s\nRunning A/B Tests: %d", top, len(abTests))

	case "sectors":
		if b.store == nil {
			return "Sector data unavailable"
		}
		secs, err := b.store.GetLatestSectors(ctx)
		if err != nil || len(secs) == 0 {
			return "No sector data available yet."
		}
		sort.Slice(secs, func(i, j int) bool { return secs[i].ChangePct > secs[j].ChangePct })
		var sb strings.Builder
		sb.WriteString("Sector Rotation:\nTop Gaining:\n")
		for i := 0; i < len(secs) && i < 3; i++ {
			sb.WriteString(fmt.Sprintf("  + %s: %.2f%%\n", secs[i].SectorName, secs[i].ChangePct))
		}
		sb.WriteString("Top Losing:\n")
		for i := len(secs) - 1; i >= 0 && i >= len(secs)-3; i-- {
			sb.WriteString(fmt.Sprintf("  - %s: %.2f%%\n", secs[i].SectorName, secs[i].ChangePct))
		}
		return sb.String()

	case "breadth":
		if b.store == nil {
			return "Breadth data unavailable"
		}
		br, err := b.store.GetLatestBreadth(ctx)
		if err != nil || br == nil {
			return "No market breadth data available yet."
		}
		ratio := float64(br.Advances)
		if br.Declines > 0 {
			ratio = float64(br.Advances) / float64(br.Declines)
		}
		thrust := br.Advances > 2*br.Declines && br.Advances > 0
		return fmt.Sprintf("Market Breadth: Adv=%d, Dec=%d, A/D=%.2f, Thrust=%v", br.Advances, br.Declines, ratio, thrust)

	case "backtest":
		strat := "orb"
		if len(parts) >= 2 {
			strat = parts[1]
		}
		if b.backtestFn == nil {
			return fmt.Sprintf("Backtest runner unavailable for %s", strat)
		}
		return b.backtestFn(ctx, strat)

	case "watch":
		if b.wl == nil {
			return "Watchlist unavailable"
		}
		if len(parts) < 2 || strings.ToLower(parts[1]) == "list" {
			items, err := b.wl.List(ctx)
			if err != nil || len(items) == 0 {
				return "Watchlist is empty."
			}
			var sb strings.Builder
			sb.WriteString("Active Watchlist:\n")
			for _, it := range items {
				sb.WriteString(fmt.Sprintf("- %s (target=%.2f, sl=%.2f) %s\n", it.Symbol, it.TargetPrice, it.StopLoss, it.AddedReason))
			}
			return sb.String()
		}
		sub := strings.ToLower(parts[1])
		if sub == "add" && len(parts) >= 3 {
			sym := strings.ToUpper(parts[2])
			var target, sl float64
			for _, tok := range parts[3:] {
				if strings.HasPrefix(tok, "target=") {
					target, _ = strconv.ParseFloat(strings.TrimPrefix(tok, "target="), 64)
				} else if strings.HasPrefix(tok, "sl=") {
					sl, _ = strconv.ParseFloat(strings.TrimPrefix(tok, "sl="), 64)
				}
			}
			if err := b.wl.Add(ctx, sym, "telegram", target, sl); err != nil {
				return "Failed adding to watchlist: " + err.Error()
			}
			return fmt.Sprintf("Added %s (target=%.2f, sl=%.2f)", sym, target, sl)
		}
		if sub == "remove" && len(parts) >= 3 {
			sym := strings.ToUpper(parts[2])
			if err := b.wl.Remove(ctx, sym); err != nil {
				return "Failed removing from watchlist: " + err.Error()
			}
			return fmt.Sprintf("Removed %s from watchlist", sym)
		}
		return "Usage: /watch list | /watch add <SYMBOL> target=<price> sl=<price> | /watch remove <SYMBOL>"

	default:
		return "Commands: /status, /signals, /pnl, /options <symbol>, /learn, /sectors, /breadth, /backtest <strategy>, /watch"
	}
}
