package api

import (
	"context"
	"fmt"
	"strings"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"

	"github.com/harshkushwah5/LVHub/internal/audit"
)

// CFAccess validates Cloudflare Access JWT assertions (Cf-Access-Jwt-Assertion).
type CFAccess struct {
	teamDomain string
	audience   string
	jwks       keyfunc.Keyfunc
	audit      *audit.Logger
}

// NewCFAccess initializes CFAccess using Cloudflare Access's JWKS endpoint.
func NewCFAccess(ctx context.Context, teamDomain, audience string) (*CFAccess, error) {
	jwksURL := fmt.Sprintf("https://%s/cdn-cgi/access/certs", strings.TrimSpace(teamDomain))
	return NewCFAccessFromJWKSURL(ctx, jwksURL, audience)
}

// NewCFAccessFromJWKSURL initializes CFAccess from an arbitrary JWKS URL (useful for testing).
func NewCFAccessFromJWKSURL(ctx context.Context, jwksURL, audience string) (*CFAccess, error) {
	k, err := keyfunc.NewDefaultCtx(ctx, []string{jwksURL})
	if err != nil {
		return nil, err
	}
	return &CFAccess{audience: strings.TrimSpace(audience), jwks: k}, nil
}

// AttachAudit attaches an append-only audit logger to CFAccess.
func (c *CFAccess) AttachAudit(al *audit.Logger) {
	if c != nil {
		c.audit = al
	}
}

// Middleware validates Cf-Access-Jwt-Assertion, checks audience, and stores user_email in Locals.
func (c *CFAccess) Middleware() fiber.Handler {
	return func(fc *fiber.Ctx) error {
		tokenStr := fc.Get("Cf-Access-Jwt-Assertion")
		if tokenStr == "" {
			if c.audit != nil {
				c.audit.Record(fc.Context(), "auth_failure", "api:"+ClientIP(fc), fc.Path(), map[string]interface{}{"reason": "missing_cf_access_token"}, "denied")
			}
			return fc.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "missing Cloudflare Access token"})
		}

		token, err := jwt.Parse(tokenStr, c.jwks.Keyfunc)
		if err != nil || !token.Valid {
			if c.audit != nil {
				c.audit.Record(fc.Context(), "auth_failure", "api:"+ClientIP(fc), fc.Path(), map[string]interface{}{"reason": "invalid_cf_access_token"}, "denied")
			}
			return fc.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid Cloudflare Access token"})
		}

		claims, ok := token.Claims.(jwt.MapClaims)
		if !ok {
			return fc.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid claims"})
		}

		if !audienceMatches(claims["aud"], c.audience) {
			if c.audit != nil {
				c.audit.Record(fc.Context(), "auth_failure", "api:"+ClientIP(fc), fc.Path(), map[string]interface{}{"reason": "audience_mismatch"}, "denied")
			}
			return fc.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "audience mismatch"})
		}

		email, _ := claims["email"].(string)
		fc.Locals("user_email", strings.ToLower(strings.TrimSpace(email)))

		return fc.Next()
	}
}

func audienceMatches(audClaim any, expected string) bool {
	if expected == "" {
		return true
	}
	switch v := audClaim.(type) {
	case string:
		return strings.Contains(v, expected)
	case []interface{}:
		for _, item := range v {
			if s, ok := item.(string); ok && strings.Contains(s, expected) {
				return true
			}
		}
	case []string:
		for _, s := range v {
			if strings.Contains(s, expected) {
				return true
			}
		}
	}
	return false
}

func requireAdminEmail(adminEmails map[string]bool, auditLog ...*audit.Logger) fiber.Handler {
	var al *audit.Logger
	if len(auditLog) > 0 {
		al = auditLog[0]
	}
	return func(c *fiber.Ctx) error {
		email, _ := c.Locals("user_email").(string)
		email = strings.ToLower(strings.TrimSpace(email))
		if email == "" || !adminEmails[email] {
			if al != nil {
				al.Record(c.Context(), "admin_auth_failure", "api:"+email, c.Path(), map[string]interface{}{"reason": "non_admin_email"}, "denied")
			}
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "admin only"})
		}
		return c.Next()
	}
}
