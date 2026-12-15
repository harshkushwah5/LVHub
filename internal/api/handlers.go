package api

import (
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// Handlers implements the Fiber REST API endpoints for LVHub.
type Handlers struct {
	store     *storage.Store
	startedAt time.Time
}

// NewHandlers constructs Handlers.
func NewHandlers(store *storage.Store) *Handlers {
	return &Handlers{store: store, startedAt: time.Now().UTC()}
}

// GetHealth handles GET /api/health.
func (h *Handlers) GetHealth(c *fiber.Ctx) error {
	dbOK := false
	if h.store != nil && h.store.Pool != nil {
		dbOK = h.store.Pool.Ping(c.Context()) == nil
	}
	return c.JSON(fiber.Map{
		"status":         "healthy",
		"version":        "1.0.0",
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
