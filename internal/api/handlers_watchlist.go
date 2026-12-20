package api

import (
	"strings"

	"github.com/gofiber/fiber/v2"
)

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
				h.audit.Record(c.Context(), "watchlist_delete", "api:"+email, sym, map[string]any{"error": err.Error()}, "error")
			}
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "watchlist_delete", "api:"+email, sym, nil, "ok")
	}
	return c.JSON(fiber.Map{"status": "removed", "symbol": sym})
}
