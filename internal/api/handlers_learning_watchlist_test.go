package api

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLearningAnalyticsWatchlistEndpointsAndMetrics(t *testing.T) {
	h := NewHandlers(nil)
	h.remoteIP = loopbackCaller // the admin routes below are called from this machine
	app := NewServer(nil, h)

	getRoutes := []string{
		"/metrics",
		"/api/learning/patterns?min_samples=10",
		"/api/learning/configs/orb",
		"/api/learning/ab-tests",
		"/api/analytics/sectors",
		"/api/analytics/breadth",
		"/api/analytics/sr/NIFTY",
		"/api/backtest/orb?days=60",
		"/api/watchlist",
	}
	for _, path := range getRoutes {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		resp, err := app.Test(req)
		require.NoError(t, err, path)
		b, _ := io.ReadAll(resp.Body)
		assert.Equal(t, http.StatusOK, resp.StatusCode, path+" body="+string(b))
		if path == "/metrics" {
			assert.Contains(t, string(b), "api_request_duration_seconds")
		}
	}

	postReq := httptest.NewRequest(http.MethodPost, "/api/watchlist", bytes.NewBufferString(`{"symbol":"RELIANCE","reason":"support","target":2900,"stop_loss":2750}`))
	postReq.Header.Set("Content-Type", "application/json")
	postResp, err := app.Test(postReq)
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, postResp.StatusCode)

	delReq := httptest.NewRequest(http.MethodDelete, "/api/watchlist/RELIANCE", nil)
	delResp, err := app.Test(delReq)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, delResp.StatusCode)
}
