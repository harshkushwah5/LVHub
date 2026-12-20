package api

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loopbackCaller(*fiber.Ctx) net.IP { return net.ParseIP("127.0.0.1") }

func callerAt(ip string) func(*fiber.Ctx) net.IP {
	return func(*fiber.Ctx) net.IP { return net.ParseIP(ip) }
}

func adminStatus(t *testing.T, h *Handlers, header map[string]string) int {
	t.Helper()
	app := NewServer(nil, h)
	req := httptest.NewRequest(http.MethodPost, "/api/composer/controls/pause", nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := app.Test(req)
	require.NoError(t, err)
	return resp.StatusCode
}

// Without Cloudflare Access or admin emails, admin routes answer only a caller on this machine.
func TestAdminRoutesWithoutAccessControlNeedALocalCaller(t *testing.T) {
	local := NewHandlers(nil)
	local.remoteIP = loopbackCaller
	assert.Equal(t, http.StatusOK, adminStatus(t, local, nil), "loopback is allowed")

	v6 := NewHandlers(nil)
	v6.remoteIP = callerAt("::1")
	assert.Equal(t, http.StatusOK, adminStatus(t, v6, nil), "IPv6 loopback is allowed")

	lan := NewHandlers(nil)
	lan.remoteIP = callerAt("192.168.1.20")
	assert.Equal(t, http.StatusForbidden, adminStatus(t, lan, nil), "a LAN address is refused")

	assert.Equal(t, http.StatusForbidden, adminStatus(t, local, map[string]string{"X-Forwarded-For": "203.0.113.9"}),
		"loopback with a forwarding header is refused")
	assert.Equal(t, http.StatusForbidden, adminStatus(t, local, map[string]string{"CF-Connecting-IP": "203.0.113.9"}),
		"loopback through a Cloudflare tunnel is refused")

	assert.Equal(t, http.StatusForbidden, adminStatus(t, NewHandlers(nil), nil), "the default peer address of a test request is not loopback")
}

// POST /api/watchlist goes through the admin check like DELETE does.
func TestPostWatchlistNeedsAdmin(t *testing.T) {
	h := NewHandlers(nil)
	h.remoteIP = callerAt("10.0.0.5")
	app := NewServer(nil, h)
	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/watchlist", nil))
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

// With admin emails configured the email check applies, wherever the caller is.
func TestAdminEmailPathUnchanged(t *testing.T) {
	h := NewHandlers(nil)
	h.adminEmails = map[string]bool{"admin@example.com": true}
	h.remoteIP = callerAt("192.168.1.20")
	app := NewServer(nil, h)
	app2 := fiber.New()
	app2.Use(func(c *fiber.Ctx) error { c.Locals("user_email", "admin@example.com"); return c.Next() })
	app2.Mount("/", app)

	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/composer/controls/pause", nil))
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "no email: refused")

	resp, err = app2.Test(httptest.NewRequest(http.MethodPost, "/api/composer/controls/pause", nil))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode, "an admin email passes from any address")
}
