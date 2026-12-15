package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWeek4OptionsEndpoints(t *testing.T) {
	h := NewHandlers(nil)
	app := NewServer(nil, h)

	routes := []string{
		"/api/options/signals?symbol=NIFTY&limit=10",
		"/api/options/trades?status=open",
		"/api/options/performance?symbol=NIFTY&days=30",
		"/api/paper/positions?status=open",
		"/api/paper/pnl?period=today",
		"/paper",
		"/api/composer/strategies?status=all",
		"/api/composer/leaderboard?days=30&min_trades=20",
		"/api/composer/primitives",
		"/api/composer/controls",
		"/api/composer/attribution",
		"/api/composer/hot-primitives?days=30",
		"/api/composer/generations?limit=20",
		"/api/composer/overfit-alerts?limit=20",
		"/api/composer/health",
		"/composer",
		"/api/backfill/jobs?status=all",
		"/api/historical/candles?symbol=NIFTY&tf=ONE_DAY",
		"/api/historical/options?symbol=NIFTY",
		"/api/historical/vix",
		"/api/backfill/lvtrade-imports?limit=20",
	}
	for _, path := range routes {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		resp, err := app.Test(req)
		require.NoError(t, err, path)
		assert.Equal(t, http.StatusOK, resp.StatusCode, path)
		body, _ := io.ReadAll(resp.Body)
		assert.NotEmpty(t, body, path)
		_ = resp.Body.Close()
	}
}
