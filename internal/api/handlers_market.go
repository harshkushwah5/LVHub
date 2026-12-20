package api

import (
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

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
