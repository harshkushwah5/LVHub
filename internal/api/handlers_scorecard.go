package api

import (
	"context"
	"strconv"

	"github.com/gofiber/fiber/v2"
)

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
