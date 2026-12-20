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

	br.Configure("http://localhost:8080", true, true, zerolog.Nop())

	_, err := br.SendCandidate(context.Background(), OutboundRequest{
		Symbol: "NIFTY", Direction: "bullish", Strategy: "consensus", EntryPrice: 100, StopLoss: 80, Target: 140, Confidence: 0.8,
	})
	require.NoError(t, err)
	assert.Equal(t, int32(3), attempts.Load())
	assert.Equal(t, []time.Duration{1 * time.Second, 2 * time.Second}, sleeps)
}

func TestLVTradeBridgeSendCandidateModesAndOutboundPersistence(t *testing.T) {
	ctx := context.Background()
	sig := OutboundRequest{SourceOptionsSignalID: 55, SourcePaperPositionID: 9, Symbol: "NIFTY", Direction: "CE", OptionType: "CE",
		EntryPrice: 140, StopLoss: 98, Target: 224, Lots: 1, Confidence: 78}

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

	id, err := br.SendCandidate(ctx, sig)
	require.NoError(t, err)
	assert.Equal(t, 0, id)
	assert.Equal(t, int32(0), calls.Load())

	// 2. Bridge enabled + dry_run=true -> HTTP called with dry_run=true
	br.SetEnabled(true)
	id2, err := br.SendCandidate(ctx, sig)
	require.NoError(t, err)
	assert.Equal(t, 1, id2)
	assert.Equal(t, int32(1), calls.Load())
	assert.Equal(t, "sent", st.statuses[id2])

	// 3. Bridge enabled + dry_run=false + HTTP failure -> outbound row still persisted before HTTP call
	br.SetDryRun(false)
	failSig := sig
	failSig.Symbol = "FAIL"
	id3, err := br.SendCandidate(ctx, failSig)
	require.Error(t, err)
	assert.Equal(t, 2, id3)
	assert.Equal(t, "timeout", st.statuses[id3])
}

func TestLVTradeBridgeSendCandidateCarriesFullLoopFields(t *testing.T) {
	var got OutboundSignal
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	st := newMockOutboundStore()
	br := NewLVTradeBridge(srv.URL, srv.Client(), st)
	br.sleepFn = func(time.Duration) {}
	br.Configure("http://localhost:8080", true, true, zerolog.Nop())

	id, err := br.SendCandidate(context.Background(), OutboundRequest{
		Symbol: "NIFTY", Direction: "bullish", OptionType: "CE", Strike: 25800,
		Expiry: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), EntryPrice: 120, StopLoss: 84, Target: 168, Confidence: 0.8,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, id)
	assert.Equal(t, 1, got.LVHubSignalID)
	assert.Equal(t, "http://localhost:8080", got.CallbackURL)
	assert.NotEmpty(t, got.IdempotencyKey)
	assert.True(t, got.DryRun, "dry_run flag must be forwarded")
	assert.Equal(t, "CE", got.OptionType)
	assert.Equal(t, "2026-12-23", got.Expiry)
	assert.Equal(t, 1, got.Lots)
	assert.Equal(t, "options_consensus", got.Strategy)
}

func TestLVTradeBridgeSendsServiceAPIKey(t *testing.T) {
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-Key")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	br := NewLVTradeBridge(srv.URL, srv.Client(), newMockOutboundStore())
	br.sleepFn = func(time.Duration) {}
	br.Configure("http://localhost:8080", true, true, zerolog.Nop())
	br.SetAPIKey("  shared-secret-key  ")
	_, err := br.SendCandidate(context.Background(), OutboundRequest{Symbol: "NIFTY", OptionType: "CE", Strike: 25800, EntryPrice: 120})
	require.NoError(t, err)
	assert.Equal(t, "shared-secret-key", gotKey)
}
