package api

import (
	"crypto/subtle"

	"github.com/gofiber/fiber/v2"

	"github.com/harshkushwah5/LVHub/internal/audit"
)

// APIKeyMiddleware enforces constant-time X-API-Key authentication on protected routes.
func APIKeyMiddleware(expectedKey string, auditLog ...*audit.Logger) fiber.Handler {
	var al *audit.Logger
	if len(auditLog) > 0 {
		al = auditLog[0]
	}
	return func(c *fiber.Ctx) error {
		if expectedKey == "" {
			if al != nil {
				al.Record(c.Context(), "auth_failure", "api:"+c.IP(), c.Path(), map[string]interface{}{"reason": "api_key_not_configured"}, "denied")
			}
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}
		key := c.Get("X-API-Key")
		if key == "" || subtle.ConstantTimeCompare([]byte(key), []byte(expectedKey)) != 1 {
			if al != nil {
				al.Record(c.Context(), "auth_failure", "api:"+c.IP(), c.Path(), map[string]interface{}{"reason": "invalid_api_key"}, "denied")
			}
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}
		return c.Next()
	}
}

// AdminMiddleware enforces constant-time X-Admin-Key authentication on destructive/admin routes.
func AdminMiddleware(adminKey string, auditLog ...*audit.Logger) fiber.Handler {
	var al *audit.Logger
	if len(auditLog) > 0 {
		al = auditLog[0]
	}
	return func(c *fiber.Ctx) error {
		if adminKey == "" {
			if al != nil {
				al.Record(c.Context(), "admin_auth_failure", "api:"+c.IP(), c.Path(), map[string]interface{}{"reason": "admin_key_not_configured"}, "denied")
			}
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}
		key := c.Get("X-Admin-Key")
		if key == "" || subtle.ConstantTimeCompare([]byte(key), []byte(adminKey)) != 1 {
			if al != nil {
				al.Record(c.Context(), "admin_auth_failure", "api:"+c.IP(), c.Path(), map[string]interface{}{"reason": "invalid_admin_key"}, "denied")
			}
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "forbidden"})
		}
		return c.Next()
	}
}
