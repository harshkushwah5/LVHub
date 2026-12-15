package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDashboardAPIEndpoints(t *testing.T) {
	app := NewServer(nil)
	for _, path := range []string{
		"/api/health",
		"/api/reports?limit=20",
		"/api/signals",
		"/api/options/NIFTY",
		"/api/pnl/daily",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		resp, err := app.Test(req)
		require.NoError(t, err, path)
		assert.Equal(t, http.StatusOK, resp.StatusCode, path)
	}
}
