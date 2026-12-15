package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/audit"
)

func TestAPIKeyAndAdminMiddleware(t *testing.T) {
	apiKey := "test-api-key-32-chars-minimum-123456"
	adminKey := "test-admin-key-32-chars-minimum-1234"
	al := audit.NewLogger(nil, zerolog.Nop())

	h := NewHandlers(nil)
	h.AttachSecurity(apiKey, adminKey, al)
	app := NewServer(nil, h)

	// /api/health and /metrics remain unauthenticated
	reqHealth := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	respHealth, err := app.Test(reqHealth)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respHealth.StatusCode)
	_ = respHealth.Body.Close()

	reqMetrics := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	respMetrics, err := app.Test(reqMetrics)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respMetrics.StatusCode)
	_ = respMetrics.Body.Close()

	// Missing X-API-Key -> 401
	reqMissing := httptest.NewRequest(http.MethodGet, "/api/reports", nil)
	respMissing, err := app.Test(reqMissing)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, respMissing.StatusCode)
	_ = respMissing.Body.Close()

	// Wrong X-API-Key -> 401
	reqWrong := httptest.NewRequest(http.MethodGet, "/api/reports", nil)
	reqWrong.Header.Set("X-API-Key", "wrong-key")
	respWrong, err := app.Test(reqWrong)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, respWrong.StatusCode)
	_ = respWrong.Body.Close()

	// Correct X-API-Key -> 200
	reqOK := httptest.NewRequest(http.MethodGet, "/api/reports", nil)
	reqOK.Header.Set("X-API-Key", apiKey)
	respOK, err := app.Test(reqOK)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respOK.StatusCode)
	_ = respOK.Body.Close()

	// Admin endpoint without X-Admin-Key -> 401
	reqAdminNoKey := httptest.NewRequest(http.MethodGet, "/api/audit", nil)
	reqAdminNoKey.Header.Set("X-API-Key", apiKey)
	respAdminNoKey, err := app.Test(reqAdminNoKey)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, respAdminNoKey.StatusCode)
	_ = respAdminNoKey.Body.Close()

	// Admin endpoint with X-API-Key + X-Admin-Key -> 200
	reqAdminOK := httptest.NewRequest(http.MethodGet, "/api/audit", nil)
	reqAdminOK.Header.Set("X-API-Key", apiKey)
	reqAdminOK.Header.Set("X-Admin-Key", adminKey)
	respAdminOK, err := app.Test(reqAdminOK)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respAdminOK.StatusCode)
	_ = respAdminOK.Body.Close()
}
