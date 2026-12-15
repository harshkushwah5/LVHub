package api

import (
	"bytes"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/audit"
	"github.com/harshkushwah5/LVHub/internal/backtest"
	"github.com/harshkushwah5/LVHub/internal/correlation"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/learning"
	"github.com/harshkushwah5/LVHub/internal/reports"
	"github.com/harshkushwah5/LVHub/internal/risk"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/harshkushwah5/LVHub/internal/watchlist"
)

// Handlers implements the Fiber REST API endpoints (Week 1 + Week 2 + Week 3).
type Handlers struct {
	store     *storage.Store
	startedAt time.Time
	tracker   *learning.PatternTracker
	wl        *watchlist.WatchlistManager
	btEngine  *backtest.BacktestEngine
	bus       *eventbus.EventBus
	riskMgr       *risk.RiskManagerV2
	vix           *correlation.VIXAnalyzer
	audit         *audit.Logger
	serviceAPIKey string
	adminEmails   map[string]bool
	cfAccess      *CFAccess
	sseLimiter    *SSERateLimiter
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
	return c.JSON(fiber.Map{
		"status":         "healthy",
		"version":        "1.0.0-week2",
		"uptime_seconds": int64(time.Since(h.startedAt).Seconds()),
		"postgres_ok":    dbOK,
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

// ExportOptionsCSV handles GET /api/export/options?symbol=NIFTY.
func (h *Handlers) ExportOptionsCSV(c *fiber.Ctx) error {
	sym := strings.ToUpper(c.Query("symbol", "NIFTY"))
	var buf bytes.Buffer
	if err := reports.ExportOptionsSnapshots(c.Context(), h.store, sym, &buf); err != nil {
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
