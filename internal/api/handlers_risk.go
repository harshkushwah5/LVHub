package api

import (
	"time"

	"github.com/rs/zerolog/log"

	"github.com/gofiber/fiber/v2"
)

// GetRiskState handles GET /api/risk/state.
func (h *Handlers) GetRiskState(c *fiber.Ctx) error {
	if h.store != nil {
		if st, err := h.store.GetRiskState(c.Context(), time.Now().UTC()); err == nil && st != nil {
			return c.JSON(st)
		}
	}
	if h.riskMgr != nil {
		active, reason, activeErr := h.riskMgr.CheckKillSwitch(c.Context())
		if activeErr != nil {
			log.Warn().Err(activeErr).Msg("check kill switch failed")
		}
		return c.JSON(fiber.Map{"kill_switch_active": active, "kill_switch_reason": reason})
	}
	return c.JSON(fiber.Map{"kill_switch_active": false})
}

// PostRiskKillSwitchReset handles POST /api/risk/killswitch/reset.
func (h *Handlers) PostRiskKillSwitchReset(c *fiber.Ctx) error {
	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.BodyParser(&body) // the body is optional: a missing or bad one leaves the defaults
	if body.Reason == "" {
		body.Reason = "manual admin reset"
	}
	email, _ := c.Locals("user_email").(string)
	if h.riskMgr != nil {
		if err := h.riskMgr.ResetKillSwitch(c.Context(), body.Reason); err != nil {
			if h.audit != nil {
				h.audit.Record(c.Context(), "killswitch_reset", "api:"+email, "kill_switch", map[string]any{"reason": body.Reason, "error": err.Error()}, "error")
			}
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "killswitch_reset", "api:"+email, "kill_switch", map[string]any{"reason": body.Reason}, "ok")
	}
	return c.JSON(fiber.Map{"status": "reset", "reason": body.Reason})
}
