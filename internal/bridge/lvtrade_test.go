package bridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLVTradeBridgeRetriesAndBackoff(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/shadow-signal", r.URL.Path)
		if attempts.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var sleeps []time.Duration
	br := NewLVTradeBridge(srv.URL, srv.Client(), nil)
	br.sleepFn = func(d time.Duration) { sleeps = append(sleeps, d) }

	err := br.SendShadowSignal(context.Background(), ShadowSignalPayload{
		Symbol: "NIFTY", Direction: "bullish", Strategy: "consensus", EntryPrice: 100, StopLoss: 80, Target: 140, Confidence: 0.8,
	})
	require.NoError(t, err)
	assert.Equal(t, int32(3), attempts.Load())
	assert.Equal(t, []time.Duration{1 * time.Second, 2 * time.Second}, sleeps)
}
