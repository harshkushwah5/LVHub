package api

import (
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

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
