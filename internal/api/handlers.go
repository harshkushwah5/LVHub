package api

import (
	"context"
	"net"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/audit"
	"github.com/harshkushwah5/LVHub/internal/bridge"
	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/composer"
	"github.com/harshkushwah5/LVHub/internal/correlation"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/learning"
	"github.com/harshkushwah5/LVHub/internal/ops"
	"github.com/harshkushwah5/LVHub/internal/paper"
	"github.com/harshkushwah5/LVHub/internal/risk"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/harshkushwah5/LVHub/internal/watchlist"
)

// Handlers implements the HTTP API endpoints.
type Handlers struct {
	store         *storage.Store
	startedAt     time.Time
	tracker       *learning.PatternTracker
	wl            *watchlist.WatchlistManager
	bus           *eventbus.EventBus
	riskMgr       *risk.Manager
	vix           *correlation.VIXAnalyzer
	audit         *audit.Logger
	serviceAPIKey string
	adminEmails   map[string]bool
	cfAccess      *CFAccess
	paperTrader   *paper.Trader
	composer      *composer.Composer
	promoter      *composer.Promoter
	costGuard     *composer.CostGuard
	weeklyBudget  int
	angel         *clients.AngelClient
	lvBridge      *bridge.LVTradeBridge
	lvCallback    *LVTradeCallbackHandler
	sseLimiter    *SSERateLimiter
	health        func(postgresOK bool) map[string]any
	scorecard     func(ctx context.Context, days int) (any, error)
	// remoteIP gives the caller's address to the local-caller admin check; nil means the TCP peer.
	remoteIP func(c *fiber.Ctx) net.IP
}

// AttachHealth sets the source of /api/health's body (the ops monitor).
func (h *Handlers) AttachHealth(f func(postgresOK bool) map[string]any) {
	h.health = f
}

// NewHandlers constructs Handlers.
func NewHandlers(store *storage.Store) *Handlers {
	var tr *learning.PatternTracker
	var wm *watchlist.WatchlistManager
	if store != nil {
		tr = learning.NewPatternTracker(store, zerolog.Nop())
		wm = watchlist.NewWatchlistManager(store, zerolog.Nop())
	}
	return &Handlers{
		store:      store,
		startedAt:  time.Now().UTC(),
		tracker:    tr,
		wl:         wm,
		vix:        correlation.NewVIXAnalyzer(nil),
		sseLimiter: NewSSERateLimiter(),
	}
}

// AttachSecurity configures service-to-service API key, Cloudflare Access JWT, admin emails, and audit logging.
func (h *Handlers) AttachSecurity(serviceAPIKey string, adminEmails map[string]bool, cfAccess *CFAccess, al *audit.Logger) {
	h.serviceAPIKey = serviceAPIKey
	h.adminEmails = adminEmails
	h.cfAccess = cfAccess
	h.audit = al
	if cfAccess != nil {
		cfAccess.AttachAudit(al)
	}
}

// AttachPaper wires the internal paper Trader into Handlers.
func (h *Handlers) AttachPaper(t *paper.Trader) {
	h.paperTrader = t
}

// AttachComposer wires the Strategy Composer and Promoter into Handlers.
func (h *Handlers) AttachComposer(c *composer.Composer, p *composer.Promoter) {
	h.composer = c
	h.promoter = p
}

// AttachComposerAuto wires CostGuard and weekly budget into Handlers.
func (h *Handlers) AttachComposerAuto(cg *composer.CostGuard, weeklyBudget int) {
	h.costGuard = cg
	h.weeklyBudget = weeklyBudget
}

// AttachAngel attaches AngelClient for manual backfill triggers.
func (h *Handlers) AttachAngel(angel *clients.AngelClient) {
	h.angel = angel
}

// AttachBridge attaches LVTradeBridge and initializes LVTradeCallbackHandler.
func (h *Handlers) AttachBridge(b *bridge.LVTradeBridge, bus *eventbus.EventBus) {
	h.lvBridge = b
	if h.store != nil {
		h.lvCallback = NewLVTradeCallbackHandler(h.store, bus, zerolog.Nop())
	} else {
		h.lvCallback = NewLVTradeCallbackHandler(nil, bus, zerolog.Nop())
	}
}

// AttachBusRiskAndVIX gives the handlers the event bus, the risk manager and the VIX analyzer.
func (h *Handlers) AttachBusRiskAndVIX(bus *eventbus.EventBus, rm *risk.Manager, vix *correlation.VIXAnalyzer) {
	if bus != nil {
		h.bus = bus
	}
	if rm != nil {
		h.riskMgr = rm
	}
	if vix != nil {
		h.vix = vix
	}
}

// GetHealth handles GET /api/health.
func (h *Handlers) GetHealth(c *fiber.Ctx) error {
	dbOK := false
	if h.store != nil && h.store.Pool != nil {
		dbOK = h.store.Pool.Ping(c.Context()) == nil
	}
	keySet := h.serviceAPIKey != ""
	if h.health != nil {
		body := h.health(dbOK)
		if body == nil {
			body = make(map[string]any)
		}
		body["service_api_key_set"] = keySet
		return c.JSON(body)
	}
	return c.JSON(fiber.Map{
		"status":              "healthy",
		"build":               ops.Build(),
		"started_at":          h.startedAt.Format(time.RFC3339),
		"uptime_seconds":      int64(time.Since(h.startedAt).Seconds()),
		"postgres_ok":         dbOK,
		"service_api_key_set": keySet,
		"note":                "research loop not attached",
	})
}

// GetReports handles GET /api/reports?limit=20.
func (h *Handlers) GetReports(c *fiber.Ctx) error {
	limit := c.QueryInt("limit", 20)
	if limit <= 0 {
		limit = 20
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"reports": []any{}})
	}
	reports, err := h.store.GetLatestReports(c.Context(), limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(reports), "reports": reports})
}

// GetSignals handles GET /api/signals.
func (h *Handlers) GetSignals(c *fiber.Ctx) error {
	limit := c.QueryInt("limit", 20)
	if limit <= 0 {
		limit = 20
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"signals": []any{}})
	}
	signals, err := h.store.GetActiveSignals(c.Context(), limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(signals), "signals": signals})
}

// GetDailyPnL handles GET /api/pnl/daily.
func (h *Handlers) GetDailyPnL(c *fiber.Ctx) error {
	if h.store == nil {
		return c.JSON(fiber.Map{"daily_pnl": 0.0})
	}
	pnl, err := h.store.GetDailyPnL(c.Context())
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"daily_pnl": pnl, "date": time.Now().UTC().Format("2006-01-02")})
}

// PostIncomingSignal handles POST /api/signals/incoming from LVTrade bridge (service-to-service API key auth).
func (h *Handlers) PostIncomingSignal(c *fiber.Ctx) error {
	var body struct {
		Symbol     string  `json:"symbol"`
		Direction  string  `json:"direction"`
		Strategy   string  `json:"strategy"`
		Confidence float64 `json:"confidence"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid payload"})
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "incoming_signal", "service:lvtrade", body.Symbol, map[string]any{
			"direction":  body.Direction,
			"strategy":   body.Strategy,
			"confidence": body.Confidence,
		}, "ok")
	}
	return c.JSON(fiber.Map{"status": "accepted", "symbol": body.Symbol})
}

// GetAudit handles GET /api/audit?action=...&since=... (admin-only).
func (h *Handlers) GetAudit(c *fiber.Ctx) error {
	if h.audit == nil {
		return c.JSON(fiber.Map{"count": 0, "entries": []any{}})
	}
	action := strings.TrimSpace(c.Query("action", ""))
	var since time.Time
	if s := strings.TrimSpace(c.Query("since", "")); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			since = t
		} else if t, err := time.Parse("2006-01-02", s); err == nil {
			since = t
		}
	}
	limit := c.QueryInt("limit", 100)
	entries, err := h.audit.Query(c.Context(), action, since, limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(entries), "entries": entries})
}
