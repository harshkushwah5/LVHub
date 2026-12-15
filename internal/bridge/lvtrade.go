package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/harshkushwah5/LVHub/internal/audit"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// ShadowSignalPayload matches LVTrade's POST /api/shadow-signal contract.
type ShadowSignalPayload struct {
	SignalID   int64   `json:"signal_id,omitempty"`
	Symbol     string  `json:"symbol"`
	Direction  string  `json:"direction"`
	Strategy   string  `json:"strategy"`
	EntryPrice float64 `json:"entry_price"`
	StopLoss   float64 `json:"stop_loss"`
	Target     float64 `json:"target"`
	Confidence float64 `json:"confidence"`
}

// LVTradeBridge posts approved shadow signals to LVTrade with exponential backoff retries.
type LVTradeBridge struct {
	baseURL       string
	httpClient    *http.Client
	store         *storage.Store
	sleepFn       func(time.Duration)
	audit         *audit.Logger
	mu            sync.Mutex
	sentSignalIDs map[int64]bool
}

// NewLVTradeBridge constructs an LVTradeBridge.
func NewLVTradeBridge(baseURL string, httpClient *http.Client, store *storage.Store) *LVTradeBridge {
	if baseURL == "" {
		baseURL = "http://localhost:8000"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &LVTradeBridge{
		baseURL:       strings.TrimRight(baseURL, "/"),
		httpClient:    httpClient,
		store:         store,
		sleepFn:       time.Sleep,
		sentSignalIDs: make(map[int64]bool),
	}
}

// AttachAudit attaches an append-only audit logger to LVTradeBridge.
func (b *LVTradeBridge) AttachAudit(al *audit.Logger) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.audit = al
}

// SendShadowSignal POSTs {LVTRADE_BASE_URL}/api/shadow-signal with 3 retries (1s/2s/4s backoff) and logs to DB.
func (b *LVTradeBridge) SendShadowSignal(ctx context.Context, sig ShadowSignalPayload) error {
	if sig.SignalID > 0 {
		b.mu.Lock()
		alreadySent := b.sentSignalIDs[sig.SignalID]
		al := b.audit
		b.mu.Unlock()
		if alreadySent {
			if al != nil {
				al.Record(ctx, "trade_replay_blocked", "system", sig.Symbol, map[string]interface{}{"signal_id": sig.SignalID}, "denied")
			}
			return fmt.Errorf("signal_id %d already sent to LVTrade (replay blocked)", sig.SignalID)
		}
	}

	raw, err := json.Marshal(sig)
	if err != nil {
		return err
	}

	backoffs := []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second}
	var lastErr error
	for attempt := 0; attempt <= 3; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, b.baseURL+"/api/shadow-signal", bytes.NewReader(raw))
		if reqErr != nil {
			return reqErr
		}
		req.Header.Set("Content-Type", "application/json")
		resp, doErr := b.httpClient.Do(req)
		if doErr == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode < 400 {
				if sig.SignalID > 0 {
					b.mu.Lock()
					b.sentSignalIDs[sig.SignalID] = true
					b.mu.Unlock()
				}
				if b.audit != nil {
					b.audit.Record(ctx, "trade_sent", "system", sig.Symbol, map[string]interface{}{
						"signal_id": sig.SignalID,
						"direction": sig.Direction,
						"strategy":  sig.Strategy,
					}, "ok")
				}
				if b.store != nil {
					_, _ = b.store.InsertReport(ctx, "lvtrade_bridge", "shadow_signal_sent", sig.Symbol, map[string]interface{}{
						"direction":  sig.Direction,
						"strategy":   sig.Strategy,
						"confidence": sig.Confidence,
						"status":     resp.StatusCode,
					}, sig.Confidence)
				}
				return nil
			}
			lastErr = fmt.Errorf("lvtrade HTTP %d: %s", resp.StatusCode, string(body))
		} else {
			lastErr = doErr
		}

		if attempt < len(backoffs) {
			b.sleepFn(backoffs[attempt])
		}
	}

	if b.store != nil {
		_, _ = b.store.InsertReport(ctx, "lvtrade_bridge", "shadow_signal_failed", sig.Symbol, map[string]interface{}{
			"error": lastErr.Error(),
		}, 0)
	}
	return lastErr
}
