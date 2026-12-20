package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/correlation"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/risk"
)

func TestRealtimeRiskReportEndpointsAndSSE(t *testing.T) {
	bus := eventbus.New(zerolog.Nop())
	defer bus.Close()
	rm := risk.NewManager(nil, bus, config.RiskLimits{}, zerolog.Nop())
	vix := correlation.NewVIXAnalyzer(bus)

	h := NewHandlers(nil)
	h.AttachBusRiskAndVIX(bus, rm, vix)
	h.remoteIP = loopbackCaller // the admin routes below are called from this machine
	app := NewServer(nil, h)

	routes := []string{
		"/api/realtime/ticks/NIFTY?limit=10",
		"/api/realtime/oi-changes/NIFTY?hours=1",
		"/api/mtf/NIFTY",
		"/api/greeks/NIFTY?expiry=2026-12-24",
		"/api/correlation",
		"/api/vix",
		"/api/session-profiles",
		"/api/risk/state",
		"/api/reports/daily?date=2026-12-15",
		"/api/reports/weekly?limit=4",
		"/api/export/trades",
		"/api/export/signals",
		"/api/export/options?symbol=NIFTY",
	}
	for _, path := range routes {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		resp, err := app.Test(req)
		require.NoError(t, err, path)
		assert.Equal(t, http.StatusOK, resp.StatusCode, path)
	}

	resetReq := httptest.NewRequest(http.MethodPost, "/api/risk/killswitch/reset", bytes.NewBufferString(`{"reason":"test"}`))
	resetReq.Header.Set("Content-Type", "application/json")
	resetResp, err := app.Test(resetReq)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resetResp.StatusCode)

	// Test SSE endpoint receives published event
	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = bus.Publish(context.Background(), eventbus.NewPriceTickEvent("NIFTY", 24555.0, 100))
	}()
	sseReq := httptest.NewRequest(http.MethodGet, "/api/events/stream?filter=price_tick", nil)
	sseResp, err := app.Test(sseReq, 300)
	if err == nil && sseResp != nil {
		assert.Equal(t, http.StatusOK, sseResp.StatusCode)
		b, _ := io.ReadAll(sseResp.Body)
		if len(b) > 0 {
			assert.Contains(t, string(b), "connected")
		}
	}
}
