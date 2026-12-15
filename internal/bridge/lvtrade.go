package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// ShadowSignalPayload matches LVTrade's POST /api/shadow-signal contract.
type ShadowSignalPayload struct {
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
	baseURL    string
	httpClient *http.Client
	store      *storage.Store
	sleepFn    func(time.Duration)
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
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: httpClient,
		store:      store,
		sleepFn:    time.Sleep,
	}
}

// SendShadowSignal POSTs {LVTRADE_BASE_URL}/api/shadow-signal with 3 retries (1s/2s/4s backoff) and logs to DB.
func (b *LVTradeBridge) SendShadowSignal(ctx context.Context, sig ShadowSignalPayload) error {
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
