package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

type mockOutboundStore struct {
	nextID   int
	inserted []storage.LVTradeOutbound
	statuses map[int]string
}

func newMockOutboundStore() *mockOutboundStore {
	return &mockOutboundStore{nextID: 1, statuses: make(map[int]string)}
}

func (m *mockOutboundStore) InsertOutboundSignal(_ context.Context, out storage.LVTradeOutbound) (int, error) {
	id := m.nextID
	m.nextID++
	out.LVHubSignalID = id
	m.inserted = append(m.inserted, out)
	m.statuses[id] = "sent"
	return id, nil
}

func (m *mockOutboundStore) UpdateOutboundStatus(_ context.Context, lvhubSignalID int, status, _, _ string) error {
	m.statuses[lvhubSignalID] = status
	return nil
}

func (m *mockOutboundStore) InsertReport(_ context.Context, _, _, _ string, _ map[string]interface{}, _ float64) (int64, error) {
	return 1, nil
}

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

func TestLVTradeBridgeSendSignalModesAndOutboundPersistence(t *testing.T) {
	ctx := context.Background()
	sig := storage.OptionsSignal{ID: 55, Symbol: "NIFTY", Direction: "CE", Premium: 140, StopLoss: 98, Confidence: 78}

	// 1. Bridge disabled -> no HTTP call, returns 0
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body OutboundSignal
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Symbol == "FAIL" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	st := newMockOutboundStore()
	br := NewLVTradeBridge(srv.URL, srv.Client(), st)
	br.sleepFn = func(time.Duration) {}
	br.Configure("http://localhost:8080", false, true, zerolog.Nop())

	id, err := br.SendSignal(ctx, sig, 9)
	require.NoError(t, err)
	assert.Equal(t, 0, id)
	assert.Equal(t, int32(0), calls.Load())

	// 2. Bridge enabled + dry_run=true -> HTTP called with dry_run=true
	br.SetEnabled(true)
	id2, err := br.SendSignal(ctx, sig, 9)
	require.NoError(t, err)
	assert.Equal(t, 1, id2)
	assert.Equal(t, int32(1), calls.Load())
	assert.Equal(t, "sent", st.statuses[id2])

	// 3. Bridge enabled + dry_run=false + HTTP failure -> outbound row still persisted before HTTP call
	br.SetDryRun(false)
	failSig := sig
	failSig.Symbol = "FAIL"
	id3, err := br.SendSignal(ctx, failSig, 10)
	require.Error(t, err)
	assert.Equal(t, 2, id3)
	assert.Equal(t, "timeout", st.statuses[id3])
}
