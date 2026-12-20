package bot

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/audit"
	"github.com/harshkushwah5/LVHub/internal/bridge"
	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/composer"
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
		if err := b.client.SendMessage(ctx, fmt.Sprintf("%d", chatID), "⛔ Admin-only command"); err != nil {
			log.Warn().Err(err).Msg("telegram send failed")
		}
		return
	}
	reply := b.HandleCommandForChat(ctx, chatID, upd.Message.Text)
	if err := b.client.SendMessage(ctx, fmt.Sprintf("%d", chatID), reply); err != nil {
		log.Warn().Err(err).Msg("telegram send failed")
	}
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

// HandleCommandForChat processes Telegram commands with per-chat challenge-response state.
func (b *Bot) HandleCommandForChat(ctx context.Context, chatID int64, text string) string {
	parts := strings.Fields(strings.TrimSpace(text))
	if len(parts) == 0 {
		return "Commands: /status, /signals, /pnl, /options <symbol>, /learn, /sectors, /breadth, /backtest <strategy>, /watch list|add|remove"
	}
	cmd := strings.ToLower(strings.TrimPrefix(parts[0], "/"))

	switch cmd {
	case "status":
		return b.cmdStatus(ctx, chatID, parts)
	case "signals":
		return b.cmdSignals(ctx, chatID, parts)
	case "pnl":
		return b.cmdPnl(ctx, chatID, parts)
	case "options":
		return b.cmdOptions(ctx, chatID, parts)
	case "learn":
		return b.cmdLearn(ctx, chatID, parts)
	case "sectors":
		return b.cmdSectors(ctx, chatID, parts)
	case "breadth":
		return b.cmdBreadth(ctx, chatID, parts)
	case "backtest":
		return b.cmdBacktest(ctx, chatID, parts)
	case "watch":
		return b.cmdWatch(ctx, chatID, parts)
	case "mtf":
		return b.cmdMtf(ctx, chatID, parts)
	case "greeks":
		return b.cmdGreeks(ctx, chatID, parts)
	case "correlation":
		return b.cmdCorrelation(ctx, chatID, parts)
	case "vix":
		return b.cmdVix(ctx, chatID, parts)
	case "session":
		return b.cmdSession(ctx, chatID, parts)
	case "killswitch":
		return b.cmdKillswitch(ctx, chatID, parts)
	case "report":
		return b.cmdReport(ctx, chatID, parts)
	case "export":
		return b.cmdExport(ctx, chatID, parts)
	case "options_signals":
		return b.cmdOptionsSignals(ctx, chatID, parts)
	case "options_trades":
		return b.cmdOptionsTrades(ctx, chatID, parts)
	case "options_perf":
		return b.cmdOptionsPerf(ctx, chatID, parts)
	case "paper_open":
		return b.cmdPaperOpen(ctx, chatID, parts)
	case "paper_history":
		return b.cmdPaperHistory(ctx, chatID, parts)
	case "paper_pnl":
		return b.cmdPaperPnl(ctx, chatID, parts)
	case "paper_close":
		return b.cmdPaperClose(ctx, chatID, parts)
	case "strategies":
		return b.cmdStrategies(ctx, chatID, parts)
	case "strategy":
		return b.cmdStrategy(ctx, chatID, parts)
	case "leaderboard":
		return b.cmdLeaderboard(ctx, chatID, parts)
	case "retire":
		return b.cmdRetire(ctx, chatID, parts)
	case "promote":
		return b.cmdPromote(ctx, chatID, parts)
	case "composer":
		return b.cmdComposer(ctx, chatID, parts)
	case "confirm_promote":
		return b.cmdConfirmPromote(ctx, chatID, parts)
	case "lineage":
		return b.cmdLineage(ctx, chatID, parts)
	case "attribution":
		return b.cmdAttribution(ctx, chatID, parts)
	case "hot_primitives":
		return b.cmdHotPrimitives(ctx, chatID, parts)
	case "overfits":
		return b.cmdOverfits(ctx, chatID, parts)
	case "backfill_status":
		return b.cmdBackfillStatus(ctx, chatID, parts)
	case "backfill_run":
		return b.cmdBackfillRun(ctx, chatID, parts)
	case "backfill_iv":
		return b.cmdBackfillIv(ctx, chatID, parts)
	case "lvtrade_import":
		return b.cmdLvtradeImport(ctx, chatID, parts)
	case "lvtrade_status":
		return b.cmdLvtradeStatus(ctx, chatID, parts)
	case "bridge_status":
		return b.cmdBridgeStatus(ctx, chatID, parts)
	case "bridge_enable":
		return b.cmdBridgeEnable(ctx, chatID, parts)
	case "bridge_live":
		return b.cmdBridgeLive(ctx, chatID, parts)
	case "bridge_confirm":
		return b.cmdBridgeConfirm(ctx, chatID, parts)
	case "bridge_disable":
		return b.cmdBridgeDisable(ctx, chatID, parts)
	case "bridge_dryrun":
		return b.cmdBridgeDryrun(ctx, chatID, parts)
	case "outbound":
		return b.cmdOutbound(ctx, chatID, parts)
	case "callbacks":
		return b.cmdCallbacks(ctx, chatID, parts)
	default:
		return "Commands: /status, /signals, /pnl, /options <symbol>, /options_signals, /options_trades, /options_perf <symbol> [days], /learn, /sectors, /breadth, /backtest <strategy>, /watch"
	}
}
