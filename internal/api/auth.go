package api

import (
	"crypto/subtle"
	"net"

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
				al.Record(c.Context(), "auth_failure", "api:"+c.IP(), c.Path(), map[string]any{"reason": "api_key_not_configured"}, "denied")
			}
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "service api key not configured"})
		}
		key := c.Get("X-API-Key")
		if key == "" || subtle.ConstantTimeCompare([]byte(key), []byte(expectedKey)) != 1 {
			if al != nil {
				al.Record(c.Context(), "auth_failure", "api:"+c.IP(), c.Path(), map[string]any{"reason": "invalid_api_key"}, "denied")
			}
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}
		return c.Next()
	}
}

// requireLocalCaller is the admin check when neither Cloudflare Access nor admin emails are
// configured: it lets a request through only from the loopback address and only when it carries
// no CF-Connecting-IP or X-Forwarded-For header, since a proxy or tunnel on this machine also
// connects from loopback. Anything else gets 403 and an audit record. remoteIP reads the TCP peer
// address; tests replace it.
func requireLocalCaller(remoteIP func(c *fiber.Ctx) net.IP, al *audit.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		ip := remoteIP(c)
		reason := ""
		switch {
		case ip == nil || !ip.IsLoopback():
			reason = "not_loopback"
		case c.Get("CF-Connecting-IP") != "" || c.Get("X-Forwarded-For") != "":
			reason = "forwarded_request"
		}
		if reason != "" {
			al.Record(c.Context(), "admin_auth_failure", "api:"+ip.String(), c.Method()+" "+c.Path(),
				map[string]any{"reason": reason}, "denied")
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "admin only: call from this machine, or configure Cloudflare Access"})
		}
		return c.Next()
	}
}

// peerIP is the TCP peer address of the request, never a header.
func peerIP(c *fiber.Ctx) net.IP { return c.Context().RemoteIP() }
