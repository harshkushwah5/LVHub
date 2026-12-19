package api

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/audit"
	"github.com/harshkushwah5/LVHub/internal/backfill"
	"github.com/harshkushwah5/LVHub/internal/backtest"
	"github.com/harshkushwah5/LVHub/internal/bridge"
	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/composer"
	"github.com/harshkushwah5/LVHub/internal/correlation"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/learning"
	"github.com/harshkushwah5/LVHub/internal/ops"
	"github.com/harshkushwah5/LVHub/internal/paper"
	"github.com/harshkushwah5/LVHub/internal/reports"
	"github.com/harshkushwah5/LVHub/internal/risk"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/harshkushwah5/LVHub/internal/watchlist"
)

// Handlers implements the Fiber REST API endpoints (Week 1 + Week 2 + Week 3).
type Handlers struct {
	store         *storage.Store
	startedAt     time.Time
	tracker       *learning.PatternTracker
	wl            *watchlist.WatchlistManager
	btEngine      *backtest.BacktestEngine
	bus           *eventbus.EventBus
	riskMgr       *risk.RiskManagerV2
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
}

// AttachScorecard sets the source of GET /api/scorecard.
func (h *Handlers) AttachScorecard(f func(ctx context.Context, days int) (any, error)) {
	h.scorecard = f
}

// GetScorecard handles GET /api/scorecard?days=30.
func (h *Handlers) GetScorecard(c *fiber.Ctx) error {
	days, _ := strconv.Atoi(c.Query("days", "30"))
	if days <= 0 || days > 365 {
		days = 30
	}
	if h.scorecard == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "scorecard not available"})
	}
	lines, err := h.scorecard(c.Context(), days)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "scorecard query failed"})
	}
	return c.JSON(fiber.Map{"days": days, "lines": lines,
		"note": "non-overlapping predictions only; verdicts need n >= 100 (30m) or 40 (close)"})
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
		btEngine:   backtest.NewBacktestEngine(nil, zerolog.Nop()),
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

// AttachWeek3 wires EventBus, RiskManagerV2, and VIXAnalyzer into Handlers.
func (h *Handlers) AttachWeek3(bus *eventbus.EventBus, rm *risk.RiskManagerV2, vix *correlation.VIXAnalyzer) {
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
	if h.health != nil {
		return c.JSON(h.health(dbOK))
	}
	return c.JSON(fiber.Map{
		"status":         "healthy",
		"build":          ops.Build(),
		"started_at":     h.startedAt.Format(time.RFC3339),
		"uptime_seconds": int64(time.Since(h.startedAt).Seconds()),
		"postgres_ok":    dbOK,
		"note":           "research loop not attached",
	})
}

// GetReports handles GET /api/reports?limit=20.
func (h *Handlers) GetReports(c *fiber.Ctx) error {
	limit, _ := strconv.Atoi(c.Query("limit", "20"))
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
	limit, _ := strconv.Atoi(c.Query("limit", "20"))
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

// GetOptionsBySymbol handles GET /api/options/:symbol.
func (h *Handlers) GetOptionsBySymbol(c *fiber.Ctx) error {
	sym := strings.ToUpper(strings.TrimSpace(c.Params("symbol")))
	if sym == "" {
		sym = "NIFTY"
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"symbol": sym, "strikes": []any{}})
	}
	snaps, err := h.store.GetLatestOptionsSnapshot(c.Context(), sym)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"symbol": sym, "count": len(snaps), "strikes": snaps})
}

// GetOptionsSignals handles GET /api/options/signals?symbol=NIFTY&limit=10.
func (h *Handlers) GetOptionsSignals(c *fiber.Ctx) error {
	sym := strings.ToUpper(strings.TrimSpace(c.Query("symbol", "")))
	limit, _ := strconv.Atoi(c.Query("limit", "10"))
	if limit <= 0 {
		limit = 10
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"symbol": sym, "count": 0, "signals": []any{}})
	}
	sigs, err := h.store.GetRecentOptionsSignals(c.Context(), sym, limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"symbol": sym, "count": len(sigs), "signals": sigs})
}

// GetOptionsTrades handles GET /api/options/trades?status=open&symbol=NIFTY.
func (h *Handlers) GetOptionsTrades(c *fiber.Ctx) error {
	sym := strings.ToUpper(strings.TrimSpace(c.Query("symbol", "")))
	status := strings.ToLower(strings.TrimSpace(c.Query("status", "open")))
	days, _ := strconv.Atoi(c.Query("days", "30"))
	if days <= 0 {
		days = 30
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"status": status, "count": 0, "trades": []any{}})
	}
	if status == "open" {
		trades, err := h.store.GetOpenOptionsTrades(c.Context(), sym)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(fiber.Map{"status": status, "count": len(trades), "trades": trades})
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	trades, err := h.store.GetOptionsTrades(c.Context(), sym, since)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": status, "count": len(trades), "trades": trades})
}

// GetOptionsPerformance handles GET /api/options/performance?symbol=NIFTY&days=30.
func (h *Handlers) GetOptionsPerformance(c *fiber.Ctx) error {
	sym := strings.ToUpper(strings.TrimSpace(c.Query("symbol", "NIFTY")))
	if sym == "" {
		sym = "NIFTY"
	}
	days, _ := strconv.Atoi(c.Query("days", "30"))
	if days <= 0 {
		days = 30
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"symbol": sym, "days": days, "performance": nil})
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	perf, err := h.store.GetOptionsPerformance(c.Context(), sym, since)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"symbol": sym, "days": days, "performance": perf})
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

// GetLearningPatterns handles GET /api/learning/patterns?min_samples=10.
func (h *Handlers) GetLearningPatterns(c *fiber.Ctx) error {
	minSamples, _ := strconv.Atoi(c.Query("min_samples", "10"))
	if h.tracker == nil {
		return c.JSON(fiber.Map{"patterns": []any{}})
	}
	pats, err := h.tracker.GetTopPatterns(c.Context(), minSamples)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"min_samples": minSamples, "patterns": pats})
}

// GetLearningConfigs handles GET /api/learning/configs/:strategy.
func (h *Handlers) GetLearningConfigs(c *fiber.Ctx) error {
	strategy := c.Params("strategy")
	if h.store == nil {
		return c.JSON(fiber.Map{"strategy": strategy, "configs": []any{}})
	}
	cfgs, err := h.store.GetAllConfigs(c.Context(), strategy)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"strategy": strategy, "configs": cfgs})
}

// GetLearningABTests handles GET /api/learning/ab-tests.
func (h *Handlers) GetLearningABTests(c *fiber.Ctx) error {
	if h.store == nil {
		return c.JSON(fiber.Map{"ab_tests": []any{}})
	}
	tests, err := h.store.GetRunningTests(c.Context())
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"ab_tests": tests})
}

// GetAnalyticsSectors handles GET /api/analytics/sectors.
func (h *Handlers) GetAnalyticsSectors(c *fiber.Ctx) error {
	if h.store == nil {
		return c.JSON(fiber.Map{"sectors": []any{}})
	}
	secs, err := h.store.GetLatestSectors(c.Context())
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"sectors": secs})
}

// GetAnalyticsBreadth handles GET /api/analytics/breadth.
func (h *Handlers) GetAnalyticsBreadth(c *fiber.Ctx) error {
	if h.store == nil {
		return c.JSON(fiber.Map{"breadth": nil})
	}
	br, err := h.store.GetLatestBreadth(c.Context())
	if err != nil {
		return c.JSON(fiber.Map{"breadth": nil})
	}
	return c.JSON(fiber.Map{"breadth": br})
}

// GetAnalyticsSR handles GET /api/analytics/sr/:symbol.
func (h *Handlers) GetAnalyticsSR(c *fiber.Ctx) error {
	sym := strings.ToUpper(c.Params("symbol"))
	if h.store == nil {
		return c.JSON(fiber.Map{"symbol": sym, "levels": []any{}})
	}
	levels, err := h.store.GetSRLevels(c.Context(), sym)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"symbol": sym, "levels": levels})
}

// GetBacktest handles GET /api/backtest/:strategy?days=60.
func (h *Handlers) GetBacktest(c *fiber.Ctx) error {
	strategy := c.Params("strategy")
	days, _ := strconv.Atoi(c.Query("days", "60"))
	if days <= 0 {
		days = 60
	}
	if h.store != nil {
		perf, err := h.store.GetStrategyPerformance(c.Context(), 10)
		if err == nil {
			return c.JSON(fiber.Map{"strategy": strategy, "days": days, "results": perf})
		}
	}
	return c.JSON(fiber.Map{"strategy": strategy, "days": days, "results": []any{}})
}

// GetWatchlist handles GET /api/watchlist.
func (h *Handlers) GetWatchlist(c *fiber.Ctx) error {
	if h.wl == nil {
		return c.JSON(fiber.Map{"items": []any{}})
	}
	items, err := h.wl.List(c.Context())
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(items), "items": items})
}

// PostWatchlist handles POST /api/watchlist.
func (h *Handlers) PostWatchlist(c *fiber.Ctx) error {
	var body struct {
		Symbol   string  `json:"symbol"`
		Reason   string  `json:"reason"`
		Target   float64 `json:"target"`
		StopLoss float64 `json:"stop_loss"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid JSON body"})
	}
	if strings.TrimSpace(body.Symbol) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "symbol is required"})
	}
	if h.wl != nil {
		if err := h.wl.Add(c.Context(), body.Symbol, body.Reason, body.Target, body.StopLoss); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "added", "symbol": strings.ToUpper(body.Symbol)})
}

// DeleteWatchlist handles DELETE /api/watchlist/:symbol.
func (h *Handlers) DeleteWatchlist(c *fiber.Ctx) error {
	sym := strings.ToUpper(c.Params("symbol"))
	email, _ := c.Locals("user_email").(string)
	if h.wl != nil {
		if err := h.wl.Remove(c.Context(), sym); err != nil {
			if h.audit != nil {
				h.audit.Record(c.Context(), "watchlist_delete", "api:"+email, sym, map[string]interface{}{"error": err.Error()}, "error")
			}
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "watchlist_delete", "api:"+email, sym, nil, "ok")
	}
	return c.JSON(fiber.Map{"status": "removed", "symbol": sym})
}

// GetRealtimeTicks handles GET /api/realtime/ticks/:symbol?limit=100.
func (h *Handlers) GetRealtimeTicks(c *fiber.Ctx) error {
	sym := strings.ToUpper(c.Params("symbol"))
	limit, _ := strconv.Atoi(c.Query("limit", "100"))
	if h.store == nil {
		return c.JSON(fiber.Map{"symbol": sym, "ticks": []any{}})
	}
	ticks, err := h.store.GetRecentTicks(c.Context(), sym, limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"symbol": sym, "ticks": ticks})
}

// GetRealtimeOIChanges handles GET /api/realtime/oi-changes/:symbol?hours=1.
func (h *Handlers) GetRealtimeOIChanges(c *fiber.Ctx) error {
	sym := strings.ToUpper(c.Params("symbol"))
	hours, _ := strconv.Atoi(c.Query("hours", "1"))
	if hours <= 0 {
		hours = 1
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"symbol": sym, "changes": []any{}})
	}
	changes, err := h.store.GetRecentOIChanges(c.Context(), sym, time.Now().UTC().Add(-time.Duration(hours)*time.Hour))
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"symbol": sym, "changes": changes})
}

// GetMTF handles GET /api/mtf/:symbol.
func (h *Handlers) GetMTF(c *fiber.Ctx) error {
	sym := strings.ToUpper(c.Params("symbol"))
	if h.store == nil {
		return c.JSON(fiber.Map{"symbol": sym, "mtf": nil})
	}
	mtf, err := h.store.GetLatestMTF(c.Context(), sym)
	if err != nil {
		return c.JSON(fiber.Map{"symbol": sym, "mtf": nil})
	}
	return c.JSON(fiber.Map{"symbol": sym, "mtf": mtf})
}

// GetGreeks handles GET /api/greeks/:symbol?expiry=YYYY-MM-DD.
func (h *Handlers) GetGreeks(c *fiber.Ctx) error {
	sym := strings.ToUpper(c.Params("symbol"))
	expStr := c.Query("expiry", time.Now().UTC().Format("2006-01-02"))
	exp, err := time.Parse("2006-01-02", expStr)
	if err != nil {
		exp = time.Now().UTC()
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"symbol": sym, "greeks": []any{}})
	}
	rows, err := h.store.GetLatestGreeks(c.Context(), sym, exp)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"symbol": sym, "expiry": exp.Format("2006-01-02"), "greeks": rows})
}

// GetCorrelation handles GET /api/correlation.
func (h *Handlers) GetCorrelation(c *fiber.Ctx) error {
	if h.store == nil {
		return c.JSON(fiber.Map{"correlations": []any{}})
	}
	corrs, err := h.store.GetCorrelations(c.Context())
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"correlations": corrs})
}

// GetVIX handles GET /api/vix.
func (h *Handlers) GetVIX(c *fiber.Ctx) error {
	if h.vix == nil {
		return c.JSON(fiber.Map{"regime": "normal", "velocity": 0.0})
	}
	return c.JSON(fiber.Map{"regime": h.vix.GetRegime(), "velocity": h.vix.GetVelocity()})
}

// GetSessionProfiles handles GET /api/session-profiles.
func (h *Handlers) GetSessionProfiles(c *fiber.Ctx) error {
	if h.store == nil {
		return c.JSON(fiber.Map{"sessions": []any{}})
	}
	profs, err := h.store.GetAllSessionProfiles(c.Context())
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"sessions": profs})
}

// GetRiskState handles GET /api/risk/state.
func (h *Handlers) GetRiskState(c *fiber.Ctx) error {
	if h.store != nil {
		if st, err := h.store.GetRiskState(c.Context(), time.Now().UTC()); err == nil && st != nil {
			return c.JSON(st)
		}
	}
	if h.riskMgr != nil {
		active, reason, _ := h.riskMgr.CheckKillSwitch(c.Context())
		return c.JSON(fiber.Map{"kill_switch_active": active, "kill_switch_reason": reason})
	}
	return c.JSON(fiber.Map{"kill_switch_active": false})
}

// PostRiskKillSwitchReset handles POST /api/risk/killswitch/reset.
func (h *Handlers) PostRiskKillSwitchReset(c *fiber.Ctx) error {
	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.BodyParser(&body)
	if body.Reason == "" {
		body.Reason = "manual admin reset"
	}
	email, _ := c.Locals("user_email").(string)
	if h.riskMgr != nil {
		if err := h.riskMgr.ResetKillSwitch(c.Context(), body.Reason); err != nil {
			if h.audit != nil {
				h.audit.Record(c.Context(), "killswitch_reset", "api:"+email, "kill_switch", map[string]interface{}{"reason": body.Reason, "error": err.Error()}, "error")
			}
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "killswitch_reset", "api:"+email, "kill_switch", map[string]interface{}{"reason": body.Reason}, "ok")
	}
	return c.JSON(fiber.Map{"status": "reset", "reason": body.Reason})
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
		h.audit.Record(c.Context(), "incoming_signal", "service:lvtrade", body.Symbol, map[string]interface{}{
			"direction":  body.Direction,
			"strategy":   body.Strategy,
			"confidence": body.Confidence,
		}, "ok")
	}
	return c.JSON(fiber.Map{"status": "accepted", "symbol": body.Symbol})
}

// GetDailyReport handles GET /api/reports/daily?date=YYYY-MM-DD.
func (h *Handlers) GetDailyReport(c *fiber.Ctx) error {
	dStr := c.Query("date", time.Now().UTC().Format("2006-01-02"))
	d, err := time.Parse("2006-01-02", dStr)
	if err != nil {
		d = time.Now().UTC()
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"date": d.Format("2006-01-02"), "report": nil})
	}
	rep, err := h.store.GetDailyReport(c.Context(), d)
	if err != nil {
		return c.JSON(fiber.Map{"date": d.Format("2006-01-02"), "report": nil})
	}
	return c.JSON(rep)
}

// GetWeeklyReports handles GET /api/reports/weekly?limit=4.
func (h *Handlers) GetWeeklyReports(c *fiber.Ctx) error {
	limit, _ := strconv.Atoi(c.Query("limit", "4"))
	if h.store == nil {
		return c.JSON(fiber.Map{"reports": []any{}})
	}
	reps, err := h.store.GetWeeklyReports(c.Context(), limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"reports": reps})
}

// ExportTradesCSV handles GET /api/export/trades?from=...&to=...
func (h *Handlers) ExportTradesCSV(c *fiber.Ctx) error {
	from, to := parseDateRange(c)
	var buf bytes.Buffer
	if err := reports.ExportTrades(c.Context(), h.store, from, to, &buf); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	c.Set("Content-Type", "text/csv")
	return c.SendString(buf.String())
}

// ExportSignalsCSV handles GET /api/export/signals?from=...&to=...
func (h *Handlers) ExportSignalsCSV(c *fiber.Ctx) error {
	from, to := parseDateRange(c)
	var buf bytes.Buffer
	if err := reports.ExportSignals(c.Context(), h.store, from, to, &buf); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	c.Set("Content-Type", "text/csv")
	return c.SendString(buf.String())
}

// ExportOptionsCSV handles GET /api/export/options?symbol=NIFTY[&from=YYYY-MM-DD&to=YYYY-MM-DD].
// Without a range it returns the latest cycle.
func (h *Handlers) ExportOptionsCSV(c *fiber.Ctx) error {
	sym := strings.ToUpper(c.Query("symbol", "NIFTY"))
	from, to := parseDateRange(c)
	var buf bytes.Buffer
	if _, err := reports.ExportOptionsSnapshots(c.Context(), h.store, sym, from, to, &buf); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	c.Set("Content-Type", "text/csv")
	return c.SendString(buf.String())
}

func parseDateRange(c *fiber.Ctx) (time.Time, time.Time) {
	var from, to time.Time
	if f := c.Query("from"); f != "" {
		from, _ = time.Parse("2006-01-02", f)
	}
	if tStr := c.Query("to"); tStr != "" {
		if t, err := time.Parse("2006-01-02", tStr); err == nil {
			to = t.Add(24*time.Hour - time.Second)
		}
	}
	return from, to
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
	limit, _ := strconv.Atoi(c.Query("limit", "100"))
	entries, err := h.audit.Query(c.Context(), action, since, limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(entries), "entries": entries})
}

// GetPaperPositions handles GET /api/paper/positions?status=open|all.
func (h *Handlers) GetPaperPositions(c *fiber.Ctx) error {
	status := strings.ToLower(strings.TrimSpace(c.Query("status", "open")))
	days, _ := strconv.Atoi(c.Query("days", "30"))
	if days <= 0 {
		days = 30
	}
	if status == "open" {
		if h.paperTrader != nil {
			pos := h.paperTrader.GetOpenPositions()
			return c.JSON(fiber.Map{"status": status, "count": len(pos), "positions": pos})
		}
		if h.store != nil {
			pos, err := h.store.GetOpenPaperPositions(c.Context())
			if err != nil {
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
			}
			return c.JSON(fiber.Map{"status": status, "count": len(pos), "positions": pos})
		}
		return c.JSON(fiber.Map{"status": status, "count": 0, "positions": []any{}})
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"status": status, "count": 0, "positions": []any{}})
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	pos, err := h.store.GetPaperPositionsSince(c.Context(), since)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": status, "count": len(pos), "positions": pos})
}

// GetPaperPositionByID handles GET /api/paper/positions/:id with full tick history.
func (h *Handlers) GetPaperPositionByID(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid position id"})
	}
	if h.store == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "position not found"})
	}
	pos, err := h.store.GetPaperPosition(c.Context(), id)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if pos == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "position not found"})
	}
	ticks, _ := h.store.GetPaperPositionTicks(c.Context(), id, 500)
	return c.JSON(fiber.Map{"position": pos, "ticks": ticks})
}

// GetPaperPnL handles GET /api/paper/pnl?period=today|week|month.
func (h *Handlers) GetPaperPnL(c *fiber.Ctx) error {
	period := strings.ToLower(strings.TrimSpace(c.Query("period", "today")))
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
	if h.store == nil {
		return c.JSON(fiber.Map{"period": period, "realized_pnl": 0, "unrealized_pnl": 0, "net_pnl": 0, "open_count": 0, "closed_count": 0})
	}
	positions, err := h.store.GetPaperPositionsSince(c.Context(), since)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	var realized, unrealized float64
	var openCount, closedCount int
	for _, p := range positions {
		if p.Status == "open" {
			openCount++
			unrealized += p.UnrealizedPnL
		} else {
			closedCount++
			realized += p.RealizedPnL
		}
	}
	return c.JSON(fiber.Map{
		"period":         period,
		"realized_pnl":   realized,
		"unrealized_pnl": unrealized,
		"net_pnl":        realized + unrealized,
		"open_count":     openCount,
		"closed_count":   closedCount,
	})
}

// PostPaperPositionClose handles POST /api/paper/positions/:id/close (admin-only).
func (h *Handlers) PostPaperPositionClose(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid position id"})
	}
	var body struct {
		ExitPremium float64 `json:"exit_premium"`
	}
	_ = c.BodyParser(&body)
	if h.paperTrader == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "paper trader unavailable"})
	}
	if err := h.paperTrader.ManualClose(c.Context(), id, body.ExitPremium); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "paper_position_close", "api:"+email, strconv.Itoa(id), map[string]interface{}{"exit_premium": body.ExitPremium}, "ok")
	}
	return c.JSON(fiber.Map{"status": "closed", "position_id": id})
}

// GetPaperDashboard serves a lightweight HTML page at GET /paper.
func (h *Handlers) GetPaperDashboard(c *fiber.Ctx) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return c.SendString(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <title>LVHub Paper Trading</title>
  <style>
    body { font-family: system-ui, sans-serif; margin: 24px; background: #0f172a; color: #e2e8f0; }
    h1, h2 { color: #38bdf8; }
    .card { background: #1e293b; padding: 16px; border-radius: 8px; margin-bottom: 16px; }
    table { width: 100%; border-collapse: collapse; margin-top: 8px; }
    th, td { padding: 8px 10px; border-bottom: 1px solid #334155; text-align: left; }
    .pos { color: #4ade80; } .neg { color: #f87171; }
  </style>
</head>
<body>
  <h1>LVHub Paper Trading Loop</h1>
  <div id="summary" class="card">Loading today's P&amp;L...</div>
  <div class="card">
    <h2>Open Positions</h2>
    <table id="open-tbl"><thead><tr><th>ID</th><th>Symbol</th><th>Type</th><th>Strike</th><th>Entry</th><th>Current</th><th>SL</th><th>Target</th><th>Unrealized P&amp;L</th></tr></thead><tbody></tbody></table>
  </div>
  <div class="card">
    <h2>Closed Positions</h2>
    <table id="closed-tbl"><thead><tr><th>ID</th><th>Symbol</th><th>Type</th><th>Strike</th><th>Entry</th><th>Exit</th><th>Status</th><th>Reason</th><th>Realized P&amp;L</th></tr></thead><tbody></tbody></table>
  </div>
  <script>
    async function refresh() {
      try {
        const [pnlR, openR, allR] = await Promise.all([
          fetch('/api/paper/pnl?period=today').then(r => r.json()),
          fetch('/api/paper/positions?status=open').then(r => r.json()),
          fetch('/api/paper/positions?status=all&days=7').then(r => r.json())
        ]);
        document.getElementById('summary').innerHTML =
          '<strong>Today:</strong> Realized ₹' + (pnlR.realized_pnl || 0).toFixed(2) +
          ' | Unrealized ₹' + (pnlR.unrealized_pnl || 0).toFixed(2) +
          ' | Net ₹' + (pnlR.net_pnl || 0).toFixed(2);
        const openBody = document.querySelector('#open-tbl tbody');
        openBody.innerHTML = (openR.positions || []).map(p =>
          '<tr><td>' + p.id + '</td><td>' + p.symbol + '</td><td>' + p.option_type + '</td><td>' + p.strike +
          '</td><td>' + p.entry_premium.toFixed(2) + '</td><td>' + p.current_premium.toFixed(2) +
          '</td><td>' + p.stop_loss.toFixed(2) + '</td><td>' + p.target.toFixed(2) +
          '</td><td class="' + (p.unrealized_pnl >= 0 ? 'pos' : 'neg') + '">₹' + p.unrealized_pnl.toFixed(2) + '</td></tr>'
        ).join('') || '<tr><td colspan="9">No open positions</td></tr>';
        const closed = (allR.positions || []).filter(p => p.status !== 'open');
        const closedBody = document.querySelector('#closed-tbl tbody');
        closedBody.innerHTML = closed.map(p =>
          '<tr><td>' + p.id + '</td><td>' + p.symbol + '</td><td>' + p.option_type + '</td><td>' + p.strike +
          '</td><td>' + p.entry_premium.toFixed(2) + '</td><td>' + (p.exit_premium || 0).toFixed(2) +
          '</td><td>' + p.status + '</td><td>' + (p.close_reason || '') +
          '</td><td class="' + (p.realized_pnl >= 0 ? 'pos' : 'neg') + '">₹' + p.realized_pnl.toFixed(2) + '</td></tr>'
        ).join('') || '<tr><td colspan="9">No closed positions</td></tr>';
      } catch (e) {}
    }
    refresh();
    setInterval(refresh, 10000);
  </script>
</body>
</html>`)
}

// GetComposerStrategies handles GET /api/composer/strategies?status=all|paper|live|retired|recommend_live.
func (h *Handlers) GetComposerStrategies(c *fiber.Ctx) error {
	status := strings.ToLower(strings.TrimSpace(c.Query("status", "all")))
	if h.store == nil {
		return c.JSON(fiber.Map{"status": status, "count": 0, "strategies": []any{}})
	}
	list, err := h.store.ListStrategies(c.Context(), status)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": status, "count": len(list), "strategies": list})
}

// GetComposerStrategyByID handles GET /api/composer/strategies/:id.
func (h *Handlers) GetComposerStrategyByID(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid strategy id"})
	}
	if h.store == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "strategy not found"})
	}
	strat, err := h.store.GetStrategyByID(c.Context(), id)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if strat == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "strategy not found"})
	}
	evals, _ := h.store.GetRecentEvaluations(c.Context(), id, 20)
	return c.JSON(fiber.Map{"strategy": strat, "recent_evaluations": evals})
}

// PostComposerStrategy handles POST /api/composer/strategies (admin-only).
func (h *Handlers) PostComposerStrategy(c *fiber.Ctx) error {
	var spec composer.StrategySpec
	if err := c.BodyParser(&spec); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid spec JSON"})
	}
	if h.composer == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "composer unavailable"})
	}
	id, err := h.composer.Register(c.Context(), spec, "operator", nil)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_register", "api:"+email, spec.Name, map[string]interface{}{"strategy_id": id}, "ok")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id, "name": spec.Name, "status": "paper"})
}

// PostComposerMutate handles POST /api/composer/strategies/:id/mutate (admin-only).
func (h *Handlers) PostComposerMutate(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid strategy id"})
	}
	if h.composer == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "composer unavailable"})
	}
	newID, err := h.composer.MutateFromParent(c.Context(), id)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_mutate", "api:"+email, strconv.Itoa(newID), map[string]interface{}{"parent_id": id}, "ok")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": newID, "parent_id": id, "status": "paper"})
}

// PostComposerPromote handles POST /api/composer/strategies/:id/promote (admin-only).
func (h *Handlers) PostComposerPromote(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid strategy id"})
	}
	if h.promoter == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "promoter unavailable"})
	}
	if err := h.promoter.PromoteToLive(c.Context(), id); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_promote", "api:"+email, strconv.Itoa(id), nil, "ok")
	}
	return c.JSON(fiber.Map{"id": id, "status": "live"})
}

// PostComposerRetire handles POST /api/composer/strategies/:id/retire (admin-only).
func (h *Handlers) PostComposerRetire(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid strategy id"})
	}
	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.BodyParser(&body)
	if body.Reason == "" {
		body.Reason = "manual retire"
	}
	if h.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "storage unavailable"})
	}
	if err := h.store.UpdateStrategyStatus(c.Context(), id, "retired", body.Reason); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_retire", "api:"+email, strconv.Itoa(id), map[string]interface{}{"reason": body.Reason}, "ok")
	}
	return c.JSON(fiber.Map{"id": id, "status": "retired", "reason": body.Reason})
}

// GetComposerLeaderboard handles GET /api/composer/leaderboard?days=30&min_trades=20.
func (h *Handlers) GetComposerLeaderboard(c *fiber.Ctx) error {
	days, _ := strconv.Atoi(c.Query("days", "30"))
	if days <= 0 {
		days = 30
	}
	minTrades, _ := strconv.Atoi(c.Query("min_trades", "20"))
	if h.store == nil {
		return c.JSON(fiber.Map{"days": days, "min_trades": minTrades, "leaderboard": []any{}})
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	board, err := h.store.GetStrategyLeaderboard(c.Context(), since, minTrades)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"days": days, "min_trades": minTrades, "leaderboard": board})
}

// GetComposerEvaluations handles GET /api/composer/evaluations/:strategy_id?limit=50.
func (h *Handlers) GetComposerEvaluations(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("strategy_id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid strategy_id"})
	}
	limit, _ := strconv.Atoi(c.Query("limit", "50"))
	if h.store == nil {
		return c.JSON(fiber.Map{"strategy_id": id, "count": 0, "evaluations": []any{}})
	}
	evals, err := h.store.GetRecentEvaluations(c.Context(), id, limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"strategy_id": id, "count": len(evals), "evaluations": evals})
}

// GetComposerPrimitives handles GET /api/composer/primitives.
func (h *Handlers) GetComposerPrimitives(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"count": len(composer.Primitives), "primitives": composer.Primitives})
}

// GetComposerControls handles GET /api/composer/controls.
func (h *Handlers) GetComposerControls(c *fiber.Ctx) error {
	if h.store == nil {
		return c.JSON(fiber.Map{"auto_generation_enabled": true, "auto_promotion_enabled": false})
	}
	ctrls, err := h.store.GetControls(c.Context())
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(ctrls)
}

// PostComposerPause handles POST /api/composer/controls/pause (admin-only).
func (h *Handlers) PostComposerPause(c *fiber.Ctx) error {
	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.BodyParser(&body)
	if body.Reason == "" {
		body.Reason = "paused by operator"
	}
	email, _ := c.Locals("user_email").(string)
	if h.store != nil {
		ctrls, _ := h.store.GetControls(c.Context())
		autoProm := false
		if ctrls != nil {
			autoProm = ctrls.AutoPromotionEnabled
		}
		if err := h.store.UpdateControls(c.Context(), false, autoProm, body.Reason, email); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_pause", "api:"+email, "composer_controls", map[string]interface{}{"reason": body.Reason}, "ok")
	}
	return c.JSON(fiber.Map{"auto_generation_enabled": false, "reason": body.Reason})
}

// PostComposerResume handles POST /api/composer/controls/resume (admin-only).
func (h *Handlers) PostComposerResume(c *fiber.Ctx) error {
	email, _ := c.Locals("user_email").(string)
	if h.store != nil {
		ctrls, _ := h.store.GetControls(c.Context())
		autoProm := false
		if ctrls != nil {
			autoProm = ctrls.AutoPromotionEnabled
		}
		if err := h.store.UpdateControls(c.Context(), true, autoProm, "", email); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_resume", "api:"+email, "composer_controls", nil, "ok")
	}
	return c.JSON(fiber.Map{"auto_generation_enabled": true})
}

// PostComposerEnableAutoPromote handles POST /api/composer/controls/enable-auto-promote (admin-only).
func (h *Handlers) PostComposerEnableAutoPromote(c *fiber.Ctx) error {
	email, _ := c.Locals("user_email").(string)
	if h.store != nil {
		ctrls, _ := h.store.GetControls(c.Context())
		autoGen := true
		if ctrls != nil {
			autoGen = ctrls.AutoGenerationEnabled
		}
		if err := h.store.UpdateControls(c.Context(), autoGen, true, "", email); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_enable_auto_promote", "api:"+email, "composer_controls", nil, "ok")
	}
	return c.JSON(fiber.Map{"auto_promotion_enabled": true})
}

// PostComposerDisableAutoPromote handles POST /api/composer/controls/disable-auto-promote (admin-only).
func (h *Handlers) PostComposerDisableAutoPromote(c *fiber.Ctx) error {
	email, _ := c.Locals("user_email").(string)
	if h.store != nil {
		ctrls, _ := h.store.GetControls(c.Context())
		autoGen := true
		if ctrls != nil {
			autoGen = ctrls.AutoGenerationEnabled
		}
		if err := h.store.UpdateControls(c.Context(), autoGen, false, "", email); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_disable_auto_promote", "api:"+email, "composer_controls", nil, "ok")
	}
	return c.JSON(fiber.Map{"auto_promotion_enabled": false})
}

// GetComposerLineage handles GET /api/composer/strategies/:id/lineage.
func (h *Handlers) GetComposerLineage(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid strategy id"})
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"strategy_id": id, "ancestors": []any{}, "descendants": []any{}})
	}
	all, err := h.store.ListStrategies(c.Context(), "all")
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	byID := make(map[int]storage.GeneratedStrategy, len(all))
	for _, s := range all {
		byID[s.ID] = s
	}
	var ancestors []storage.GeneratedStrategy
	curr, ok := byID[id]
	for ok && curr.ParentID != nil {
		p, exists := byID[*curr.ParentID]
		if !exists {
			break
		}
		ancestors = append(ancestors, p)
		curr = p
	}
	var descendants []storage.GeneratedStrategy
	for _, s := range all {
		if s.ParentID != nil && *s.ParentID == id {
			descendants = append(descendants, s)
		}
	}
	return c.JSON(fiber.Map{"strategy_id": id, "ancestors": ancestors, "descendants": descendants})
}

// GetComposerAttribution handles GET /api/composer/attribution?from=&to=.
func (h *Handlers) GetComposerAttribution(c *fiber.Ctx) error {
	from, to := parseDateRange(c)
	if from.IsZero() {
		from = time.Now().UTC().AddDate(0, 0, -30)
	}
	if to.IsZero() {
		to = time.Now().UTC()
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"attribution": []any{}})
	}
	rows, err := h.store.GetAttributionRange(c.Context(), from, to)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"from": from.Format("2006-01-02"), "to": to.Format("2006-01-02"), "attribution": rows})
}

// GetComposerHotPrimitives handles GET /api/composer/hot-primitives?days=30.
func (h *Handlers) GetComposerHotPrimitives(c *fiber.Ctx) error {
	days, _ := strconv.Atoi(c.Query("days", "30"))
	if days <= 0 {
		days = 30
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"days": days, "primitives": []any{}})
	}
	board, err := h.store.GetStrategyLeaderboard(c.Context(), time.Now().UTC().AddDate(0, 0, -days), 1)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	counts := make(map[string]int)
	for _, p := range board {
		if p.WinRate < 0.50 {
			continue
		}
		st, err := h.store.GetStrategyByID(c.Context(), p.StrategyID)
		if err != nil || st == nil {
			continue
		}
		for _, prim := range composer.Primitives {
			if strings.Contains(string(st.Spec), prim.Name) {
				counts[prim.Name]++
			}
		}
	}
	return c.JSON(fiber.Map{"days": days, "hot_primitives": counts})
}

// GetComposerGenerations handles GET /api/composer/generations?limit=20.
func (h *Handlers) GetComposerGenerations(c *fiber.Ctx) error {
	limit, _ := strconv.Atoi(c.Query("limit", "20"))
	if h.store == nil {
		return c.JSON(fiber.Map{"count": 0, "generations": []any{}})
	}
	gens, err := h.store.GetRecentGenerations(c.Context(), limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(gens), "generations": gens})
}

// GetComposerOverfitAlerts handles GET /api/composer/overfit-alerts?limit=20.
func (h *Handlers) GetComposerOverfitAlerts(c *fiber.Ctx) error {
	limit, _ := strconv.Atoi(c.Query("limit", "20"))
	if h.store == nil {
		return c.JSON(fiber.Map{"count": 0, "alerts": []any{}})
	}
	alerts, err := h.store.GetOverfitAlerts(c.Context(), limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(alerts), "alerts": alerts})
}

// GetComposerHealth handles GET /api/composer/health.
func (h *Handlers) GetComposerHealth(c *fiber.Ctx) error {
	throttled := false
	if h.costGuard != nil {
		throttled = h.costGuard.IsThrottled()
	}
	budget := h.weeklyBudget
	if budget <= 0 {
		budget = 20
	}
	var weekCreated, weekDupRejected int
	if h.store != nil {
		now := time.Now().UTC()
		weekStart := now.AddDate(0, 0, -7)
		weekCreated, _ = h.store.CountGenerationsInRange(c.Context(), weekStart, now)
		if gens, err := h.store.GetRecentGenerations(c.Context(), 20); err == nil {
			for _, g := range gens {
				weekDupRejected += g.ChildrenRejectedDup
			}
		}
	}
	return c.JSON(fiber.Map{
		"throttled":         throttled,
		"weekly_budget":     budget,
		"weekly_created":    weekCreated,
		"dup_rejected_last": weekDupRejected,
	})
}

// GetComposerDashboard serves a lightweight HTML + inline SVG page at GET /composer.
func (h *Handlers) GetComposerDashboard(c *fiber.Ctx) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return c.SendString(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <title>LVHub Strategy Composer</title>
  <style>
    body { font-family: system-ui, sans-serif; margin: 24px; background: #0f172a; color: #e2e8f0; }
    h1, h2 { color: #38bdf8; }
    .card { background: #1e293b; padding: 16px; border-radius: 8px; margin-bottom: 16px; }
    table { width: 100%; border-collapse: collapse; margin-top: 8px; }
    th, td { padding: 8px 10px; border-bottom: 1px solid #334155; text-align: left; }
  </style>
</head>
<body>
  <h1>LVHub Strategy Composer</h1>
  <div id="health" class="card">Loading composer health...</div>
  <div class="card">
    <h2>Family Tree &amp; Leaderboard</h2>
    <svg width="100%" height="80" id="tree-svg"><text x="12" y="40" fill="#94a3b8">Strategy lineage graph</text></svg>
    <table id="lb-tbl"><thead><tr><th>ID</th><th>Name</th><th>Status</th><th>Trades</th><th>Win Rate</th><th>Edge</th><th>PnL</th></tr></thead><tbody></tbody></table>
  </div>
  <script>
    async function load() {
      try {
        const [hl, lb] = await Promise.all([
          fetch('/api/composer/health').then(r => r.json()),
          fetch('/api/composer/leaderboard?days=30&min_trades=1').then(r => r.json())
        ]);
        document.getElementById('health').innerHTML =
          'Throttled: <strong>' + hl.throttled + '</strong> | Weekly Budget: ' + hl.weekly_created + '/' + hl.weekly_budget;
        const tb = document.querySelector('#lb-tbl tbody');
        tb.innerHTML = (lb.leaderboard || []).map(r =>
          '<tr><td>' + r.strategy_id + '</td><td>' + r.strategy_name + '</td><td>' + r.status + '</td><td>' + r.paper_trades +
          '</td><td>' + (r.win_rate * 100).toFixed(1) + '%</td><td>' + (r.baseline_delta * 100).toFixed(1) + '%</td><td>₹' + r.total_pnl.toFixed(2) + '</td></tr>'
        ).join('') || '<tr><td colspan="7">No leaderboard data yet</td></tr>';
      } catch (e) {}
    }
    load();
  </script>
</body>
</html>`)
}

// GetBackfillJobs handles GET /api/backfill/jobs?status=all|pending|running|completed|failed.
func (h *Handlers) GetBackfillJobs(c *fiber.Ctx) error {
	status := strings.ToLower(strings.TrimSpace(c.Query("status", "all")))
	if h.store == nil {
		return c.JSON(fiber.Map{"status": status, "count": 0, "jobs": []any{}})
	}
	jobs, err := h.store.ListBackfillJobs(c.Context(), status)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": status, "count": len(jobs), "jobs": jobs})
}

// GetBackfillJobByID handles GET /api/backfill/jobs/:id.
func (h *Handlers) GetBackfillJobByID(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid job id"})
	}
	if h.store == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "job not found"})
	}
	j, err := h.store.GetBackfillJob(c.Context(), id)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"job": j})
}

// PostBackfillJob handles POST /api/backfill/jobs (admin-only).
func (h *Handlers) PostBackfillJob(c *fiber.Ctx) error {
	var body struct {
		JobType   string `json:"job_type"`
		Symbol    string `json:"symbol"`
		Timeframe string `json:"timeframe"`
		From      string `json:"from"`
		To        string `json:"to"`
	}
	if err := c.BodyParser(&body); err != nil || body.JobType == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "job_type is required"})
	}
	to := time.Now().UTC()
	if body.To != "" {
		if t, err := time.Parse("2006-01-02", body.To); err == nil {
			to = t
		}
	}
	from := to.AddDate(0, 0, -180)
	if body.From != "" {
		if t, err := time.Parse("2006-01-02", body.From); err == nil {
			from = t
		}
	}
	if h.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "storage unavailable"})
	}
	id, err := h.store.CreateBackfillJob(c.Context(), body.JobType, strings.ToUpper(body.Symbol), body.Timeframe, from, to)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	sched := backfill.NewScheduler(h.store, h.angel, nil, zerolog.Nop())
	go func() { _ = sched.RunPending(c.Context()) }()
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id, "status": "pending"})
}

// PostBackfillJobRetry handles POST /api/backfill/jobs/:id/retry (admin-only).
func (h *Handlers) PostBackfillJobRetry(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid job id"})
	}
	if h.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "storage unavailable"})
	}
	if err := h.store.RetryBackfillJob(c.Context(), id); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	sched := backfill.NewScheduler(h.store, h.angel, nil, zerolog.Nop())
	go func() { _ = sched.RunPending(c.Context()) }()
	return c.JSON(fiber.Map{"id": id, "status": "pending"})
}

// GetHistoricalCandles handles GET /api/historical/candles?symbol=NIFTY&tf=FIFTEEN_MINUTE&from=&to=.
func (h *Handlers) GetHistoricalCandles(c *fiber.Ctx) error {
	sym := strings.ToUpper(strings.TrimSpace(c.Query("symbol", "NIFTY")))
	tf := strings.ToUpper(strings.TrimSpace(c.Query("tf", "ONE_DAY")))
	from, to := parseDateRange(c)
	if from.IsZero() {
		from = time.Now().UTC().AddDate(0, 0, -180)
	}
	if to.IsZero() {
		to = time.Now().UTC()
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"symbol": sym, "timeframe": tf, "count": 0, "candles": []any{}})
	}
	candles, err := h.store.GetHistoricalCandles(c.Context(), sym, tf, from, to)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"symbol": sym, "timeframe": tf, "count": len(candles), "candles": candles})
}

// GetHistoricalOptions handles GET /api/historical/options?symbol=NIFTY&expiry=&date=.
func (h *Handlers) GetHistoricalOptions(c *fiber.Ctx) error {
	sym := strings.ToUpper(strings.TrimSpace(c.Query("symbol", "NIFTY")))
	var expPtr, datePtr *time.Time
	if s := strings.TrimSpace(c.Query("expiry", "")); s != "" {
		if t, err := time.Parse("2006-01-02", s); err == nil {
			expPtr = &t
		}
	}
	if s := strings.TrimSpace(c.Query("date", "")); s != "" {
		if t, err := time.Parse("2006-01-02", s); err == nil {
			datePtr = &t
		}
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"symbol": sym, "count": 0, "options": []any{}})
	}
	rows, err := h.store.GetHistoricalOptionEOD(c.Context(), sym, expPtr, datePtr)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"symbol": sym, "count": len(rows), "options": rows})
}

// GetHistoricalVIX handles GET /api/historical/vix?from=&to=.
func (h *Handlers) GetHistoricalVIX(c *fiber.Ctx) error {
	from, to := parseDateRange(c)
	if from.IsZero() {
		from = time.Now().UTC().AddDate(0, 0, -180)
	}
	if to.IsZero() {
		to = time.Now().UTC()
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"count": 0, "vix": []any{}})
	}
	rows, err := h.store.GetHistoricalVIX(c.Context(), from, to)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(rows), "vix": rows})
}

// PostLVTradeImport handles POST /api/backfill/lvtrade-import (admin-only).
func (h *Handlers) PostLVTradeImport(c *fiber.Ctx) error {
	var body struct {
		LVTradePath string `json:"lvtrade_path"`
	}
	_ = c.BodyParser(&body)
	if body.LVTradePath == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "lvtrade_path is required"})
	}
	if h.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "storage unavailable"})
	}
	imp := backfill.NewLVTradeImporter(h.store, body.LVTradePath, zerolog.Nop())
	res, err := imp.ImportAll(c.Context())
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "lvtrade_import", "api:"+email, body.LVTradePath, map[string]interface{}{
			"history_inserted": res.HistoryCandles.RowsInserted,
			"shadow_inserted":  res.ShadowCandles.RowsInserted,
		}, "ok")
	}
	return c.JSON(res)
}

// GetLVTradeImports handles GET /api/backfill/lvtrade-imports?limit=20.
func (h *Handlers) GetLVTradeImports(c *fiber.Ctx) error {
	limit, _ := strconv.Atoi(c.Query("limit", "20"))
	if h.store == nil {
		return c.JSON(fiber.Map{"count": 0, "imports": []any{}})
	}
	rows, err := h.store.GetRecentLVTradeImports(c.Context(), limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(rows), "imports": rows})
}

// GetRealtimeQuotes handles GET /api/realtime/quotes for the dashboard Market card.
func (h *Handlers) GetRealtimeQuotes(c *fiber.Ctx) error {
	nifty := fiber.Map{"ltp": 0.0, "change_pct": 0.0}
	banknifty := fiber.Map{"ltp": 0.0, "change_pct": 0.0}
	vix := fiber.Map{"value": 0.0, "regime": "—"}

	if h.store != nil {
		if ticks, err := h.store.GetRecentTicks(c.Context(), "Nifty 50", 1); err == nil && len(ticks) > 0 {
			nifty["ltp"] = ticks[0].LTP
		} else if ticks, err := h.store.GetRecentTicks(c.Context(), "NIFTY", 1); err == nil && len(ticks) > 0 {
			nifty["ltp"] = ticks[0].LTP
		}
		if ticks, err := h.store.GetRecentTicks(c.Context(), "Nifty Bank", 1); err == nil && len(ticks) > 0 {
			banknifty["ltp"] = ticks[0].LTP
		} else if ticks, err := h.store.GetRecentTicks(c.Context(), "BANKNIFTY", 1); err == nil && len(ticks) > 0 {
			banknifty["ltp"] = ticks[0].LTP
		}
		if reps, err := h.store.GetLatestReports(c.Context(), 10); err == nil {
			for _, r := range reps {
				if r.AgentName == "market_trend" {
					if vv, ok := r.Data["vix"]; ok {
						vix["value"] = vv
					}
					if vr, ok := r.Data["vix_regime"]; ok {
						vix["regime"] = vr
					}
					break
				}
			}
		}
	}
	if h.vix != nil {
		if reg := h.vix.GetRegime(); reg != "" {
			vix["regime"] = reg
		}
	}

	return c.JSON(fiber.Map{
		"nifty":     nifty,
		"banknifty": banknifty,
		"vix":       vix,
	})
}
