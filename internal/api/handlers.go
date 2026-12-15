package api

import (
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/backtest"
	"github.com/harshkushwah5/LVHub/internal/learning"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/harshkushwah5/LVHub/internal/watchlist"
)

// Handlers implements the Fiber REST API endpoints (Week 1 + Week 2).
type Handlers struct {
	store     *storage.Store
	startedAt time.Time
	tracker   *learning.PatternTracker
	wl        *watchlist.WatchlistManager
	btEngine  *backtest.BacktestEngine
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
		store:     store,
		startedAt: time.Now().UTC(),
		tracker:   tr,
		wl:        wm,
		btEngine:  backtest.NewBacktestEngine(nil, zerolog.Nop()),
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
	if h.wl != nil {
		if err := h.wl.Remove(c.Context(), sym); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	return c.JSON(fiber.Map{"status": "removed", "symbol": sym})
}
