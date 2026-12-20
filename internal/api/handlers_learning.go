package api

import (
	"strconv"

	"github.com/gofiber/fiber/v2"
)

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
