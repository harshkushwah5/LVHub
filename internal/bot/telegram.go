package bot

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/audit"
	"github.com/harshkushwah5/LVHub/internal/backfill"
	"github.com/harshkushwah5/LVHub/internal/bridge"
	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/composer"
	"github.com/harshkushwah5/LVHub/internal/greeks"
	"github.com/harshkushwah5/LVHub/internal/learning"
	"github.com/harshkushwah5/LVHub/internal/paper"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/harshkushwah5/LVHub/internal/watchlist"
)

type killswitchChallenge struct {
	code      string
	reason    string
	expiresAt time.Time
}

// Bot handles Telegram long-polling commands (/status, /signals, /pnl, /options, /learn, /sectors, /breadth, /backtest, /watch).
type Bot struct {
	client           *clients.TelegramClient
	store            *storage.Store
	chatID           string
	tracker          *learning.PatternTracker
	wl               *watchlist.WatchlistManager
	backtestFn       func(ctx context.Context, strategy string) string
	allowedChatIDs   map[int64]bool
	adminChatIDs     map[int64]bool
	audit            *audit.Logger
	paperTrader      *paper.Trader
	composer         *composer.Composer
	promoter         *composer.Promoter
	autoPromoter     *composer.AutoPromoter
	angel            *clients.AngelClient
	lvBridge         *bridge.LVTradeBridge
	mu               sync.Mutex
	challenges       map[int64]killswitchChallenge
	bridgeChallenges map[int64]killswitchChallenge
}

// NewBot creates a Telegram Bot.
func NewBot(client *clients.TelegramClient, store *storage.Store, chatID string) *Bot {
	var tr *learning.PatternTracker
	var wm *watchlist.WatchlistManager
	if store != nil {
		tr = learning.NewPatternTracker(store, zerolog.Nop())
		wm = watchlist.NewWatchlistManager(store, zerolog.Nop())
	}
	return &Bot{
		client:           client,
		store:            store,
		chatID:           chatID,
		tracker:          tr,
		wl:               wm,
		allowedChatIDs:   make(map[int64]bool),
		adminChatIDs:     make(map[int64]bool),
		challenges:       make(map[int64]killswitchChallenge),
		bridgeChallenges: make(map[int64]killswitchChallenge),
	}
}

// SetAllowedChats configures allowed and admin Telegram chat IDs.
func (b *Bot) SetAllowedChats(allowed, admins []int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.allowedChatIDs = make(map[int64]bool, len(allowed))
	for _, id := range allowed {
		b.allowedChatIDs[id] = true
	}
	b.adminChatIDs = make(map[int64]bool, len(admins))
	for _, id := range admins {
		b.adminChatIDs[id] = true
	}
}

// AttachAudit attaches an append-only audit logger to the bot.
func (b *Bot) AttachAudit(al *audit.Logger) {
	b.audit = al
}

// AttachPaper attaches the internal paper Trader to the bot.
func (b *Bot) AttachPaper(t *paper.Trader) {
	b.paperTrader = t
}

// AttachComposer attaches the Strategy Composer and Promoter to the bot.
func (b *Bot) AttachComposer(c *composer.Composer, p *composer.Promoter) {
	b.composer = c
	b.promoter = p
}

// AttachComposerAuto attaches AutoPromoter for /confirm_promote.
func (b *Bot) AttachComposerAuto(ap *composer.AutoPromoter) {
	b.autoPromoter = ap
}

// AttachAngel attaches AngelClient for /backfill_run.
func (b *Bot) AttachAngel(angel *clients.AngelClient) {
	b.angel = angel
}

// AttachBridge attaches LVTradeBridge for /bridge_* commands.
func (b *Bot) AttachBridge(br *bridge.LVTradeBridge) {
	b.lvBridge = br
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
			b.handleUpdate(ctx, upd)
		}
	}
}

func (b *Bot) handleUpdate(ctx context.Context, upd clients.TelegramUpdate) {
	if upd.Message == nil || !strings.HasPrefix(upd.Message.Text, "/") {
		return
	}
	chatID := upd.Message.Chat.ID
	if len(b.allowedChatIDs) > 0 && !b.allowedChatIDs[chatID] {
		log.Warn().Int64("chat_id", chatID).Msg("unauthorized telegram sender")
		if b.audit != nil {
			b.audit.Record(ctx, "auth_failure", fmt.Sprintf("telegram:%d", chatID), upd.Message.Text, nil, "denied")
		}
		return
	}
	if isDestructiveTelegramCmd(upd.Message.Text) && len(b.adminChatIDs) > 0 && !b.adminChatIDs[chatID] {
		if b.audit != nil {
			b.audit.Record(ctx, "admin_auth_failure", fmt.Sprintf("telegram:%d", chatID), upd.Message.Text, nil, "denied")
		}
		_ = b.client.SendMessage(ctx, fmt.Sprintf("%d", chatID), "⛔ Admin-only command")
		return
	}
	reply := b.HandleCommandForChat(ctx, chatID, upd.Message.Text)
	_ = b.client.SendMessage(ctx, fmt.Sprintf("%d", chatID), reply)
}

func isDestructiveTelegramCmd(text string) bool {
	parts := strings.Fields(strings.TrimSpace(text))
	if len(parts) == 0 {
		return false
	}
	cmd := strings.ToLower(strings.TrimPrefix(parts[0], "/"))
	switch cmd {
	case "stop", "paper_close", "retire", "promote", "confirm_promote", "backfill_run", "backfill_iv", "lvtrade_import",
		"bridge_enable", "bridge_disable", "bridge_live", "bridge_dryrun", "bridge_confirm":
		return true
	case "composer":
		return len(parts) >= 2 && !strings.EqualFold(parts[1], "status")
	case "killswitch":
		return len(parts) >= 2 && (strings.EqualFold(parts[1], "reset") || strings.EqualFold(parts[1], "confirm"))
	case "watch":
		return len(parts) >= 2 && strings.EqualFold(parts[1], "remove")
	}
	return false
}

// HandleCommand processes Week 1 + Week 2 + Week 3 + Week 4 Telegram commands.
func (b *Bot) HandleCommand(ctx context.Context, text string) string {
	return b.HandleCommandForChat(ctx, 0, text)
}

// HandleCommandForChat processes Telegram commands with per-chat challenge-response state.
func (b *Bot) HandleCommandForChat(ctx context.Context, chatID int64, text string) string {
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

	case "mtf":
		sym := "NIFTY"
		if len(parts) >= 2 {
			sym = strings.ToUpper(parts[1])
		}
		if b.store == nil {
			return "MTF data unavailable"
		}
		mtf, err := b.store.GetLatestMTF(ctx, sym)
		if err != nil || mtf == nil {
			return fmt.Sprintf("No MTF analysis for %s", sym)
		}
		return fmt.Sprintf("MTF %s: dir=%s, confluence=%.2f", sym, mtf.Direction, mtf.ConfluenceScore)

	case "greeks":
		sym := "NIFTY"
		strike := 24500.0
		optType := "CE"
		if len(parts) >= 2 {
			sym = strings.ToUpper(parts[1])
		}
		if len(parts) >= 3 {
			strike, _ = strconv.ParseFloat(parts[2], 64)
		}
		if len(parts) >= 4 {
			optType = strings.ToUpper(parts[3])
		}
		g := greeks.Compute(greeks.GreeksInput{Spot: strike, Strike: strike, TTE: 7.0 / 365.0, IV: 0.16, Rate: 0.065, OptionType: optType})
		return fmt.Sprintf("Greeks %s %.0f%s: Δ=%.3f Γ=%.5f Θ=%.2f ν=%.2f", sym, strike, optType, g.Delta, g.Gamma, g.Theta, g.Vega)

	case "correlation":
		if b.store == nil {
			return "Correlation data unavailable"
		}
		corrs, err := b.store.GetCorrelations(ctx)
		if err != nil || len(corrs) == 0 {
			return "No correlation data yet."
		}
		var sb strings.Builder
		sb.WriteString("Correlations (60d):\n")
		for _, c := range corrs {
			sb.WriteString(fmt.Sprintf("- %s: %.3f\n", c.Pair, c.Correlation))
		}
		return sb.String()

	case "vix":
		return "VIX Regime: normal (check /api/vix for live velocity)"

	case "session":
		if b.store == nil {
			return "Session profiles unavailable"
		}
		profs, err := b.store.GetAllSessionProfiles(ctx)
		if err != nil || len(profs) == 0 {
			return "No session profiles yet."
		}
		var sb strings.Builder
		sb.WriteString("Session Profiles:\n")
		for _, p := range profs {
			sb.WriteString(fmt.Sprintf("- %s: win=%.1f%%, move=%.2f%% (%d days)\n", p.SessionName, p.WinRate, p.AvgMovePct, p.SampleDays))
		}
		return sb.String()

	case "killswitch":
		if b.store == nil {
			return "Risk state unavailable"
		}
		if len(parts) >= 2 && strings.ToLower(parts[1]) == "reset" {
			reason := "telegram reset"
			if len(parts) >= 3 {
				reason = strings.Join(parts[2:], " ")
			}
			n, _ := rand.Int(rand.Reader, big.NewInt(900000))
			code := fmt.Sprintf("%06d", n.Int64()+100000)
			b.mu.Lock()
			b.challenges[chatID] = killswitchChallenge{
				code:      code,
				reason:    reason,
				expiresAt: time.Now().UTC().Add(60 * time.Second),
			}
			b.mu.Unlock()
			log.Info().Int64("chat_id", chatID).Msg("kill switch reset challenge issued")
			if b.audit != nil {
				b.audit.Record(ctx, "killswitch_reset_challenge", fmt.Sprintf("telegram:%d", chatID), "kill_switch", map[string]interface{}{"reason": reason}, "ok")
			}
			return fmt.Sprintf("Confirm within 60s with: /killswitch confirm %s", code)
		}
		if len(parts) >= 3 && strings.ToLower(parts[1]) == "confirm" {
			code := strings.TrimSpace(parts[2])
			b.mu.Lock()
			ch, ok := b.challenges[chatID]
			if ok {
				delete(b.challenges, chatID)
			}
			b.mu.Unlock()
			if !ok || time.Now().UTC().After(ch.expiresAt) || ch.code != code {
				log.Warn().Int64("chat_id", chatID).Msg("invalid or expired kill switch confirmation code")
				if b.audit != nil {
					b.audit.Record(ctx, "killswitch_reset", fmt.Sprintf("telegram:%d", chatID), "kill_switch", map[string]interface{}{"reason": "invalid_or_expired_code"}, "denied")
				}
				return "Invalid or expired confirmation code."
			}
			_ = b.store.UpsertRiskState(ctx, time.Now().UTC(), storage.RiskState{KillSwitchActive: false, KillSwitchReason: "telegram reset: " + ch.reason})
			log.Info().Int64("chat_id", chatID).Str("reason", ch.reason).Msg("kill switch reset confirmed")
			if b.audit != nil {
				b.audit.Record(ctx, "killswitch_reset", fmt.Sprintf("telegram:%d", chatID), "kill_switch", map[string]interface{}{"reason": ch.reason}, "ok")
			}
			return "Kill switch reset: " + ch.reason
		}
		rs, err := b.store.GetRiskState(ctx, time.Now().UTC())
		if err != nil || rs == nil {
			return "Kill Switch: INACTIVE"
		}
		return fmt.Sprintf("Kill Switch: active=%v (%s) | DD=%.2f%%", rs.KillSwitchActive, rs.KillSwitchReason, rs.DrawdownPct)

	case "report":
		if b.store == nil {
			return "Reports unavailable"
		}
		if len(parts) >= 2 && strings.ToLower(parts[1]) == "week" {
			reps, err := b.store.GetWeeklyReports(ctx, 1)
			if err != nil || len(reps) == 0 {
				return "No weekly report available yet."
			}
			return fmt.Sprintf("Weekly Report: PnL=₹%.2f, Best=%s, Worst=%s", reps[0].PnL, reps[0].BestStrategy, reps[0].WorstStrategy)
		}
		rep, err := b.store.GetDailyReport(ctx, time.Now().UTC())
		if err != nil || rep == nil {
			return "No daily report for today yet."
		}
		return fmt.Sprintf("Daily Report (%s): PnL=₹%.2f", rep.ReportDate.Format("2006-01-02"), rep.PnL)

	case "export":
		return "CSV Export URLs: /api/export/trades, /api/export/signals, /api/export/options"

	case "options_signals":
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

	case "options_trades":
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

	case "options_perf":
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

	case "paper_open":
		var positions []storage.PaperPosition
		if b.paperTrader != nil {
			positions = b.paperTrader.GetOpenPositions()
		} else if b.store != nil {
			positions, _ = b.store.GetOpenPaperPositions(ctx)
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

	case "paper_history":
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

	case "paper_pnl":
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

	case "paper_close":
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

	case "strategies":
		if b.store == nil {
			return "Strategies unavailable"
		}
		strats, err := b.store.GetActiveStrategies(ctx)
		if err != nil || len(strats) == 0 {
			return "No active generated strategies."
		}
		var sb strings.Builder
		sb.WriteString("Active Strategies:\n")
		for _, s := range strats {
			sb.WriteString(fmt.Sprintf("- #%d %s [%s] (%s)\n", s.ID, s.Name, s.Status, s.CreatedBy))
		}
		return sb.String()

	case "strategy":
		if b.store == nil || len(parts) < 2 {
			return "Usage: /strategy <id>"
		}
		id, err := strconv.Atoi(parts[1])
		if err != nil || id <= 0 {
			return "Invalid strategy ID"
		}
		s, err := b.store.GetStrategyByID(ctx, id)
		if err != nil || s == nil {
			return fmt.Sprintf("Strategy #%d not found.", id)
		}
		return fmt.Sprintf("Strategy #%d %s [%s]: %s\nSpec: %s", s.ID, s.Name, s.Status, s.Description, string(s.Spec))

	case "leaderboard":
		if b.store == nil {
			return "Leaderboard unavailable"
		}
		days := 30
		if len(parts) >= 2 {
			if d, err := strconv.Atoi(parts[1]); err == nil && d > 0 {
				days = d
			}
		}
		board, err := b.store.GetStrategyLeaderboard(ctx, time.Now().UTC().AddDate(0, 0, -days), 1)
		if err != nil || len(board) == 0 {
			return fmt.Sprintf("No strategy leaderboard data in last %dd.", days)
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("Strategy Leaderboard (%dd):\n", days))
		for i, p := range board {
			if i >= 10 {
				break
			}
			sb.WriteString(fmt.Sprintf("%d. %s [%s]: trades=%d win=%.1f%% edge=%+.1f%% PnL=₹%.2f\n",
				i+1, p.StrategyName, p.Status, p.PaperTrades, p.WinRate*100, p.BaselineDelta*100, p.TotalPnL))
		}
		return sb.String()

	case "retire":
		if b.store == nil || len(parts) < 3 {
			return "Usage: /retire <id> <reason>"
		}
		id, err := strconv.Atoi(parts[1])
		if err != nil || id <= 0 {
			return "Invalid strategy ID"
		}
		reason := strings.Join(parts[2:], " ")
		if err := b.store.UpdateStrategyStatus(ctx, id, "retired", reason); err != nil {
			return "Failed retiring strategy: " + err.Error()
		}
		if b.audit != nil {
			b.audit.Record(ctx, "composer_retire", fmt.Sprintf("telegram:%d", chatID), strconv.Itoa(id), map[string]interface{}{"reason": reason}, "ok")
		}
		return fmt.Sprintf("Retired strategy #%d: %s", id, reason)

	case "promote":
		if b.promoter == nil || len(parts) < 2 {
			return "Usage: /promote <id>"
		}
		id, err := strconv.Atoi(parts[1])
		if err != nil || id <= 0 {
			return "Invalid strategy ID"
		}
		if err := b.promoter.PromoteToLive(ctx, id); err != nil {
			return "Promote failed: " + err.Error()
		}
		if b.audit != nil {
			b.audit.Record(ctx, "composer_promote", fmt.Sprintf("telegram:%d", chatID), strconv.Itoa(id), nil, "ok")
		}
		return fmt.Sprintf("Promoted strategy #%d to live.", id)

	case "composer":
		if b.store == nil {
			return "Composer unavailable"
		}
		sub := "status"
		if len(parts) >= 2 {
			sub = strings.ToLower(parts[1])
		}
		switch sub {
		case "pause":
			reason := "paused via telegram"
			if len(parts) >= 3 {
				reason = strings.Join(parts[2:], " ")
			}
			ctrls, _ := b.store.GetControls(ctx)
			autoProm := ctrls != nil && ctrls.AutoPromotionEnabled
			_ = b.store.UpdateControls(ctx, false, autoProm, reason, fmt.Sprintf("telegram:%d", chatID))
			return "Composer auto-generation paused: " + reason
		case "resume":
			ctrls, _ := b.store.GetControls(ctx)
			autoProm := ctrls != nil && ctrls.AutoPromotionEnabled
			_ = b.store.UpdateControls(ctx, true, autoProm, "", fmt.Sprintf("telegram:%d", chatID))
			return "Composer auto-generation resumed."
		case "enable_auto_promote":
			ctrls, _ := b.store.GetControls(ctx)
			autoGen := ctrls == nil || ctrls.AutoGenerationEnabled
			_ = b.store.UpdateControls(ctx, autoGen, true, "", fmt.Sprintf("telegram:%d", chatID))
			return "Composer auto-promotion ENABLED (requires Telegram confirmation per candidate)."
		case "disable_auto_promote":
			ctrls, _ := b.store.GetControls(ctx)
			autoGen := ctrls == nil || ctrls.AutoGenerationEnabled
			_ = b.store.UpdateControls(ctx, autoGen, false, "", fmt.Sprintf("telegram:%d", chatID))
			return "Composer auto-promotion DISABLED."
		default:
			ctrls, _ := b.store.GetControls(ctx)
			weekCreated, _ := b.store.CountGenerationsInRange(ctx, time.Now().UTC().AddDate(0, 0, -7), time.Now().UTC())
			if ctrls == nil {
				return fmt.Sprintf("Composer: weekly_created=%d/20", weekCreated)
			}
			return fmt.Sprintf("Composer: auto_gen=%v, auto_promote=%v, weekly_created=%d/20",
				ctrls.AutoGenerationEnabled, ctrls.AutoPromotionEnabled, weekCreated)
		}

	case "confirm_promote":
		if b.autoPromoter == nil || len(parts) < 3 {
			return "Usage: /confirm_promote <id> <code>"
		}
		id, err := strconv.Atoi(parts[1])
		if err != nil || id <= 0 {
			return "Invalid strategy ID"
		}
		if err := b.autoPromoter.ConfirmPromote(ctx, id, parts[2], fmt.Sprintf("telegram:%d", chatID)); err != nil {
			return "Confirmation failed: " + err.Error()
		}
		return fmt.Sprintf("Strategy #%d auto-promotion confirmed and set to LIVE.", id)

	case "lineage":
		if b.store == nil || len(parts) < 2 {
			return "Usage: /lineage <id>"
		}
		id, err := strconv.Atoi(parts[1])
		if err != nil || id <= 0 {
			return "Invalid strategy ID"
		}
		all, err := b.store.ListStrategies(ctx, "all")
		if err != nil {
			return "Failed loading lineage: " + err.Error()
		}
		var children []string
		var parentInfo string
		for _, s := range all {
			if s.ID == id && s.ParentID != nil {
				parentInfo = fmt.Sprintf("parent=#%d", *s.ParentID)
			}
			if s.ParentID != nil && *s.ParentID == id {
				children = append(children, fmt.Sprintf("#%d(%s)", s.ID, s.Name))
			}
		}
		if parentInfo == "" {
			parentInfo = "root"
		}
		return fmt.Sprintf("Lineage #%d: %s | children=%v", id, parentInfo, children)

	case "attribution":
		if b.store == nil {
			return "Attribution unavailable"
		}
		period := "today"
		if len(parts) >= 2 {
			period = strings.ToLower(parts[1])
		}
		now := time.Now().UTC()
		from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		if period == "week" {
			from = now.AddDate(0, 0, -7)
		} else if period == "month" {
			from = now.AddDate(0, 0, -30)
		}
		rows, err := b.store.GetAttributionRange(ctx, from, now)
		if err != nil || len(rows) == 0 {
			return fmt.Sprintf("No strategy attribution data for %s.", period)
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("Attribution (%s):\n", period))
		for _, r := range rows {
			sb.WriteString(fmt.Sprintf("- %s: PnL=₹%.2f (%d trades, %d missed)\n",
				r.StrategyName, r.ContributedPnL, r.ContributedTrades, r.FiredWithoutTrade))
		}
		return sb.String()

	case "hot_primitives":
		if b.store == nil {
			return "Hot primitives unavailable"
		}
		days := 30
		if len(parts) >= 2 {
			if d, err := strconv.Atoi(parts[1]); err == nil && d > 0 {
				days = d
			}
		}
		board, _ := b.store.GetStrategyLeaderboard(ctx, time.Now().UTC().AddDate(0, 0, -days), 1)
		counts := make(map[string]int)
		for _, p := range board {
			if p.WinRate < 0.50 {
				continue
			}
			if st, err := b.store.GetStrategyByID(ctx, p.StrategyID); err == nil && st != nil {
				for _, prim := range composer.Primitives {
					if strings.Contains(string(st.Spec), prim.Name) {
						counts[prim.Name]++
					}
				}
			}
		}
		if len(counts) == 0 {
			return fmt.Sprintf("No hot primitives in last %dd.", days)
		}
		return fmt.Sprintf("Hot primitives (%dd): %v", days, counts)

	case "overfits":
		if b.store == nil {
			return "Overfit alerts unavailable"
		}
		alerts, err := b.store.GetOverfitAlerts(ctx, 10)
		if err != nil || len(alerts) == 0 {
			return "No overfitting alerts."
		}
		var sb strings.Builder
		sb.WriteString("Recent Overfit Alerts:\n")
		for _, a := range alerts {
			sb.WriteString(fmt.Sprintf("- #%d: train=%.1f%% recent=%.1f%% div=%.1f%% (%s)\n",
				a.StrategyID, a.TrainWinRate*100, a.RecentWinRate*100, a.DivergencePct*100, a.ActionTaken))
		}
		return sb.String()

	case "backfill_status":
		if b.store == nil {
			return "Backfill status unavailable"
		}
		jobs, err := b.store.ListBackfillJobs(ctx, "all")
		if err != nil || len(jobs) == 0 {
			return "No backfill jobs recorded."
		}
		var sb strings.Builder
		sb.WriteString("Backfill Jobs:\n")
		for i, j := range jobs {
			if i >= 10 {
				break
			}
			sb.WriteString(fmt.Sprintf("- #%d %s %s/%s [%s] stored=%d\n", j.ID, j.JobType, j.Symbol, j.Timeframe, j.Status, j.RowsStored))
		}
		return sb.String()

	case "backfill_run":
		if b.store == nil {
			return "Backfill unavailable"
		}
		days := 180
		to := time.Now().UTC()
		sched := backfill.NewScheduler(b.store, b.angel, nil, zerolog.Nop())
		if len(parts) >= 2 && strings.ToLower(parts[1]) == "candles" && len(parts) >= 4 {
			sym := strings.ToUpper(parts[2])
			tf := strings.ToUpper(parts[3])
			if tf == "5M" {
				tf = "FIVE_MINUTE"
			} else if tf == "15M" {
				tf = "FIFTEEN_MINUTE"
			} else if tf == "1D" {
				tf = "ONE_DAY"
			}
			if len(parts) >= 5 {
				if d, err := strconv.Atoi(parts[4]); err == nil && d > 0 {
					days = d
				}
			}
			_, _ = sched.EnqueueJob(ctx, "candles", sym, tf, to.AddDate(0, 0, -days), to)
		} else {
			if len(parts) >= 3 {
				if d, err := strconv.Atoi(parts[2]); err == nil && d > 0 {
					days = d
				}
			}
			from := to.AddDate(0, 0, -days)
			_, _ = sched.EnqueueJob(ctx, "candles", "NIFTY", "ONE_DAY", from, to)
			_, _ = sched.EnqueueJob(ctx, "candles", "BANKNIFTY", "ONE_DAY", from, to)
			_, _ = sched.EnqueueJob(ctx, "vix", "INDIAVIX", "ONE_DAY", from, to)
			_, _ = sched.EnqueueJob(ctx, "bhavcopy", "", "DAILY_EOD", from, to)
		}
		go func() { _ = sched.RunPending(context.Background()) }()
		return fmt.Sprintf("Enqueued backfill (%dd) in background.", days)

	case "backfill_iv":
		if b.store == nil {
			return "Backfill IV unavailable"
		}
		ivc := backfill.NewIVComputer(b.store, zerolog.Nop())
		n, err := ivc.ComputeMissingIV(ctx)
		if err != nil {
			return "IV compute failed: " + err.Error()
		}
		return fmt.Sprintf("Computed implied volatility for %d EOD option rows.", n)

	case "lvtrade_import":
		if b.store == nil {
			return "LVTrade import unavailable"
		}
		lvPath := strings.TrimSpace(os.Getenv("LVTRADE_DATA_PATH"))
		if lvPath == "" {
			lvPath = "D:/harsh/Trade tool/data"
		}
		imp := backfill.NewLVTradeImporter(b.store, lvPath, zerolog.Nop())
		go func() { _, _ = imp.ImportAll(context.Background()) }()
		return fmt.Sprintf("Started LVTrade local import from %s in background.", lvPath)

	case "lvtrade_status":
		if b.store == nil {
			return "LVTrade import status unavailable"
		}
		rows, err := b.store.GetRecentLVTradeImports(ctx, 10)
		if err != nil || len(rows) == 0 {
			return "No LVTrade imports recorded."
		}
		var sb strings.Builder
		sb.WriteString("Recent LVTrade Imports:\n")
		return sb.String()

	case "bridge_status":
		enabled, dryRun := false, true
		if b.lvBridge != nil {
			enabled, dryRun = b.lvBridge.Status()
		}
		var sentToday int
		if b.store != nil {
			now := time.Now().UTC()
			start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
			if rows, err := b.store.GetOutboundSince(ctx, start); err == nil {
				sentToday = len(rows)
			}
		}
		return fmt.Sprintf("Bridge: enabled=%v, dry_run=%v, sent_today=%d", enabled, dryRun, sentToday)

	case "bridge_enable":
		if b.lvBridge == nil {
			return "Bridge unavailable"
		}
		n, _ := rand.Int(rand.Reader, big.NewInt(900000))
		code := fmt.Sprintf("%06d", n.Int64()+100000)
		b.mu.Lock()
		b.bridgeChallenges[chatID] = killswitchChallenge{code: code, reason: "enable", expiresAt: time.Now().UTC().Add(60 * time.Second)}
		b.mu.Unlock()
		return fmt.Sprintf("Confirm enabling bridge (dry_run=true) within 60s: /bridge_confirm %s", code)

	case "bridge_live":
		if b.lvBridge == nil {
			return "Bridge unavailable"
		}
		n, _ := rand.Int(rand.Reader, big.NewInt(900000))
		code := fmt.Sprintf("%06d", n.Int64()+100000)
		b.mu.Lock()
		b.bridgeChallenges[chatID] = killswitchChallenge{code: code, reason: "live", expiresAt: time.Now().UTC().Add(60 * time.Second)}
		b.mu.Unlock()
		return fmt.Sprintf("WARNING: Confirm turning DRY_RUN OFF within 60s: /bridge_confirm %s", code)

	case "bridge_confirm":
		if b.lvBridge == nil || len(parts) < 2 {
			return "Usage: /bridge_confirm <code>"
		}
		b.mu.Lock()
		ch, ok := b.bridgeChallenges[chatID]
		if ok {
			delete(b.bridgeChallenges, chatID)
		}
		b.mu.Unlock()
		if !ok || time.Now().UTC().After(ch.expiresAt) || ch.code != strings.TrimSpace(parts[1]) {
			return "Invalid or expired bridge confirmation code."
		}
		if ch.reason == "enable" {
			b.lvBridge.SetEnabled(true)
			b.lvBridge.SetDryRun(true)
			return "Bridge ENABLED (dry_run=true)."
		}
		if ch.reason == "live" {
			b.lvBridge.SetDryRun(false)
			return "Bridge DRY_RUN=false (LIVE signal sends active)."
		}
		return "Unknown bridge action."

	case "bridge_disable":
		if b.lvBridge == nil {
			return "Bridge unavailable"
		}
		b.lvBridge.SetEnabled(false)
		return "Bridge DISABLED."

	case "bridge_dryrun":
		if b.lvBridge == nil {
			return "Bridge unavailable"
		}
		b.lvBridge.SetDryRun(true)
		return "Bridge set to DRY_RUN=true."

	case "outbound":
		if b.store == nil {
			return "Outbound unavailable"
		}
		now := time.Now().UTC()
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		rows, err := b.store.GetOutboundSince(ctx, start)
		if err != nil || len(rows) == 0 {
			return "No outbound signals today."
		}
		var sb strings.Builder
		sb.WriteString("Today's Outbound Signals:\n")
		for _, r := range rows {
			sb.WriteString(fmt.Sprintf("- #%d %s %s [%s] order=%s\n", r.LVHubSignalID, r.Symbol, r.Direction, r.Status, r.LVTradeOrderID))
		}
		return sb.String()

	case "callbacks":
		if b.store == nil {
			return "Callbacks unavailable"
		}
		now := time.Now().UTC()
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		rows, err := b.store.GetCallbacksSince(ctx, start)
		if err != nil || len(rows) == 0 {
			return "No callbacks received today."
		}
		var sb strings.Builder
		sb.WriteString("Today's Callbacks:\n")
		for _, r := range rows {
			sb.WriteString(fmt.Sprintf("- sig=#%d %s applied=%v\n", r.LVHubSignalID, r.CallbackType, r.Applied))
		}
		return sb.String()

	default:
		return "Commands: /status, /signals, /pnl, /options <symbol>, /options_signals, /options_trades, /options_perf <symbol> [days], /learn, /sectors, /breadth, /backtest <strategy>, /watch"
	}
}
