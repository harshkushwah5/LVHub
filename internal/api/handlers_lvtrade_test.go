package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

type mockCallbackStore struct {
	mu           sync.Mutex
	nextCBID     int64
	callbacks    map[string]int64
	applied      map[int64]bool
	outbound     map[int]*storage.LVTradeOutbound
	closedPaper  map[int]float64
	observations int
	riskPnL      float64
}

func newMockCallbackStore() *mockCallbackStore {
	return &mockCallbackStore{
		nextCBID:    1,
		callbacks:   make(map[string]int64),
		applied:     make(map[int64]bool),
		outbound:    make(map[int]*storage.LVTradeOutbound),
		closedPaper: make(map[int]float64),
	}
}

func (m *mockCallbackStore) StoreCallback(_ context.Context, _ int, _ string, _ []byte, idemKey string) (int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, exists := m.callbacks[idemKey]; exists {
		return id, false, nil
	}
	id := m.nextCBID
	m.nextCBID++
	m.callbacks[idemKey] = id
	return id, true, nil
}

func (m *mockCallbackStore) MarkCallbackApplied(_ context.Context, cbID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.applied[cbID] = true
	return nil
}

func (m *mockCallbackStore) MarkCallbackApplyError(_ context.Context, _ int64, _ string) error {
	return nil
}

func (m *mockCallbackStore) GetOutboundByLVHubID(_ context.Context, lvhubSignalID int) (*storage.LVTradeOutbound, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.outbound[lvhubSignalID]
	if !ok {
		return nil, fmt.Errorf("not found")
	}
	return o, nil
}

func (m *mockCallbackStore) UpdateOutboundStatus(_ context.Context, lvhubSignalID int, status, orderID, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if o, ok := m.outbound[lvhubSignalID]; ok {
		o.Status = status
		if orderID != "" {
			o.LVTradeOrderID = orderID
		}
	}
	return nil
}

func (m *mockCallbackStore) ClosePaperPositionWithReality(_ context.Context, positionID int, _ float64, realizedPnL float64, _ string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closedPaper[positionID] = realizedPnL
	return nil
}

func (m *mockCallbackStore) InsertPatternObservation(_ context.Context, _ string, _ map[string]interface{}, _ string, _ float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.observations++
	return nil
}

func (m *mockCallbackStore) UpdateRiskStateWithTrade(_ context.Context, _ time.Time, pnl float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.riskPnL += pnl
	return nil
}

func TestLVTradeCallbackEndpoint(t *testing.T) {
	const serviceKey = "service-key-32-chars-minimum-123456"
	st := newMockCallbackStore()
	st.outbound[101] = &storage.LVTradeOutbound{
		LVHubSignalID:         101,
		SourcePaperPositionID: 7,
		Symbol:                "NIFTY",
		Direction:             "CE",
		Strategy:              "options_consensus",
		EntryPrice:            142.0,
	}

	bus := eventbus.New(zerolog.Nop())
	defer bus.Close()
	closedCh := bus.Subscribe(eventbus.EventTradeClosed, 4)

	h := NewHandlers(nil)
	h.AttachSecurity(serviceKey, nil, nil, nil)
	h.lvCallback = NewLVTradeCallbackHandler(st, bus, zerolog.Nop())
	app := NewServer(nil, h)

	closeBody, _ := json.Marshal(LVTradeCallbackRequest{
		LVHubSignalID:  101,
		Type:           "close",
		IdempotencyKey: "lvhub-101-close",
		LVTradeOrderID: "ORD-999",
		ExitPrice:      168.0,
		PnL:            1950.0,
		ExitReason:     "target_hit",
		Timestamp:      time.Now().UTC(),
	})

	// 1. Missing API key -> 401
	reqNoKey := httptest.NewRequest(http.MethodPost, "/api/lvtrade/callback", bytes.NewReader(closeBody))
	reqNoKey.Header.Set("Content-Type", "application/json")
	respNoKey, err := app.Test(reqNoKey)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, respNoKey.StatusCode)
	_ = respNoKey.Body.Close()

	// 2. Wrong API key -> 401
	reqBadKey := httptest.NewRequest(http.MethodPost, "/api/lvtrade/callback", bytes.NewReader(closeBody))
	reqBadKey.Header.Set("Content-Type", "application/json")
	reqBadKey.Header.Set("X-API-Key", "wrong")
	respBadKey, err := app.Test(reqBadKey)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, respBadKey.StatusCode)
	_ = respBadKey.Body.Close()

	// 3. Valid close callback -> 200, reconciles paper position, records pattern, publishes event
	reqOK := httptest.NewRequest(http.MethodPost, "/api/lvtrade/callback", bytes.NewReader(closeBody))
	reqOK.Header.Set("Content-Type", "application/json")
	reqOK.Header.Set("X-API-Key", serviceKey)
	respOK, err := app.Test(reqOK)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respOK.StatusCode)
	_ = respOK.Body.Close()

	assert.Equal(t, "closed", st.outbound[101].Status)
	assert.InDelta(t, 1950.0, st.closedPaper[7], 0.01)
	assert.Equal(t, 1, st.observations)
	assert.InDelta(t, 1950.0, st.riskPnL, 0.01)
	ev := <-closedCh
	assert.Equal(t, eventbus.EventTradeClosed, ev.Type)

	// 4. Duplicate resend -> 200 with duplicate=true, not re-applied
	reqDup := httptest.NewRequest(http.MethodPost, "/api/lvtrade/callback", bytes.NewReader(closeBody))
	reqDup.Header.Set("Content-Type", "application/json")
	reqDup.Header.Set("X-API-Key", serviceKey)
	respDup, err := app.Test(reqDup)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respDup.StatusCode)
	var dupResp map[string]any
	_ = json.NewDecoder(respDup.Body).Decode(&dupResp)
	_ = respDup.Body.Close()
	assert.Equal(t, true, dupResp["duplicate"])
	assert.Equal(t, 1, st.observations)

	// 5. Unknown lvhub_signal_id -> 500
	unknownBody, _ := json.Marshal(LVTradeCallbackRequest{
		LVHubSignalID:  9999,
		Type:           "ack",
		IdempotencyKey: "lvhub-9999-ack",
	})
	reqUnk := httptest.NewRequest(http.MethodPost, "/api/lvtrade/callback", bytes.NewReader(unknownBody))
	reqUnk.Header.Set("Content-Type", "application/json")
	reqUnk.Header.Set("X-API-Key", serviceKey)
	respUnk, err := app.Test(reqUnk)
	require.NoError(t, err)
	assert.Equal(t, http.StatusInternalServerError, respUnk.StatusCode)
	_ = respUnk.Body.Close()
}
