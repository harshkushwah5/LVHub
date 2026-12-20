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

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// OutboundStore abstracts storage operations for LVTradeBridge.
type OutboundStore interface {
	InsertOutboundSignal(ctx context.Context, out storage.LVTradeOutbound) (int, error)
	UpdateOutboundStatus(ctx context.Context, lvhubSignalID int, status, orderID, errMsg string) error
}

// OutboundSignal is the payload sent to LVTrade's /api/shadow-signal; LVTrade answers it through the callback URL.
type OutboundSignal struct {
	LVHubSignalID  int     `json:"lvhub_signal_id"`
	CallbackURL    string  `json:"callback_url"`
	IdempotencyKey string  `json:"idempotency_key"`
	Symbol         string  `json:"symbol"`
	Direction      string  `json:"direction"`
	Strategy       string  `json:"strategy"`
	EntryPrice     float64 `json:"entry_price"`
	StopLoss       float64 `json:"stop_loss"`
	Target         float64 `json:"target"`
	OptionType     string  `json:"option_type,omitempty"`
	Strike         float64 `json:"strike,omitempty"`
	Expiry         string  `json:"expiry,omitempty"`
	Lots           int     `json:"lots"`
	Confidence     float64 `json:"confidence"`
	DryRun         bool    `json:"dry_run"`
}

// LVTradeBridge posts approved shadow signals to LVTrade with exponential backoff retries.
type LVTradeBridge struct {
	baseURL     string
	httpClient  *http.Client
	store       OutboundStore
	sleepFn     func(time.Duration)
	callbackURL string
	apiKey      string
	enabled     bool
	dryRun      bool
	log         zerolog.Logger
	mu          sync.Mutex
	onMode      func(enabled, dryRun bool)
}

// SetModeObserver is told every change of enabled or dry_run made after start (API or Telegram),
// so the change is recorded in ops_events.
func (b *LVTradeBridge) SetModeObserver(f func(enabled, dryRun bool)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onMode = f
}

func (b *LVTradeBridge) notifyMode() {
	b.mu.Lock()
	f, enabled, dryRun := b.onMode, b.enabled, b.dryRun
	b.mu.Unlock()
	if f != nil {
		f(enabled, dryRun)
	}
}

// NewLVTradeBridge constructs an LVTradeBridge.
func NewLVTradeBridge(baseURL string, httpClient *http.Client, store OutboundStore) *LVTradeBridge {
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
		dryRun:     true,
	}
}

// Configure sets callback URL, enabled state, and dry_run mode.
func (b *LVTradeBridge) Configure(callbackURL string, enabled, dryRun bool, logger zerolog.Logger) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.callbackURL = strings.TrimRight(callbackURL, "/")
	b.enabled = enabled
	b.dryRun = dryRun
	b.log = logger
}

// SetAPIKey sets the shared service key sent as X-API-Key; LVTrade rejects /api/shadow-signal without it.
func (b *LVTradeBridge) SetAPIKey(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.apiKey = strings.TrimSpace(key)
}

// Status returns (enabled, dryRun).
func (b *LVTradeBridge) Status() (bool, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.enabled, b.dryRun
}

// SetEnabled toggles bridge enabled state.
func (b *LVTradeBridge) SetEnabled(enabled bool) {
	b.mu.Lock()
	b.enabled = enabled
	b.mu.Unlock()
	b.notifyMode()
}

// SetDryRun toggles dry-run mode.
func (b *LVTradeBridge) SetDryRun(dryRun bool) {
	b.mu.Lock()
	b.dryRun = dryRun
	b.mu.Unlock()
	b.notifyMode()
}

// OutboundRequest describes one approved trade candidate to forward to LVTrade.
// Strike/Expiry/OptionType let LVTrade resolve the exact NFO contract for its shadow book.
type OutboundRequest struct {
	SourceOptionsSignalID int
	SourcePaperPositionID int
	Symbol                string
	Direction             string
	Strategy              string
	OptionType            string
	Strike                float64
	Expiry                time.Time
	EntryPrice            float64
	StopLoss              float64
	Target                float64
	Lots                  int
	Confidence            float64
}

// SendCandidate records the outbound row, then POSTs a payload that carries
// lvhub_signal_id, callback_url, idempotency_key and the current dry_run flag. Returns (0, nil) when disabled.
func (b *LVTradeBridge) SendCandidate(ctx context.Context, req OutboundRequest) (int, error) {
	b.mu.Lock()
	enabled := b.enabled
	dryRun := b.dryRun
	cbURL := b.callbackURL
	b.mu.Unlock()

	if !enabled {
		b.log.Info().Str("symbol", req.Symbol).Msg("bridge disabled, signal not sent to LVTrade")
		return 0, nil
	}
	if req.Lots <= 0 {
		req.Lots = 1
	}
	if req.Strategy == "" {
		req.Strategy = "options_consensus"
	}

	outbound := storage.LVTradeOutbound{
		SourceOptionsSignalID: req.SourceOptionsSignalID,
		SourcePaperPositionID: req.SourcePaperPositionID,
		Symbol:                req.Symbol,
		Direction:             req.Direction,
		Strategy:              req.Strategy,
		EntryPrice:            req.EntryPrice,
		StopLoss:              req.StopLoss,
		Target:                req.Target,
		Confidence:            req.Confidence,
		LotsSent:              req.Lots,
	}

	lvhubSignalID := 1
	if b.store != nil {
		var err error
		lvhubSignalID, err = b.store.InsertOutboundSignal(ctx, outbound)
		if err != nil {
			b.log.Error().Err(err).Str("symbol", req.Symbol).Msg("lvtrade outbound insert failed")
			return 0, err
		}
	}

	payload := OutboundSignal{
		LVHubSignalID:  lvhubSignalID,
		CallbackURL:    cbURL,
		IdempotencyKey: fmt.Sprintf("lvhub-%d-%d", lvhubSignalID, time.Now().UnixNano()),
		Symbol:         req.Symbol,
		Direction:      req.Direction,
		Strategy:       req.Strategy,
		OptionType:     req.OptionType,
		Strike:         req.Strike,
		EntryPrice:     req.EntryPrice,
		StopLoss:       req.StopLoss,
		Target:         req.Target,
		Lots:           req.Lots,
		Confidence:     req.Confidence,
		DryRun:         dryRun,
	}
	if !req.Expiry.IsZero() {
		payload.Expiry = req.Expiry.Format("2006-01-02")
	}

	if err := b.postPayloadWithRetry(ctx, payload); err != nil {
		if b.store != nil {
			if err := b.store.UpdateOutboundStatus(ctx, lvhubSignalID, "timeout", "", err.Error()); err != nil {
				b.log.Warn().Err(err).Msg("update outbound status failed")
			}
		}
		b.log.Error().Err(err).Int("lvhub_signal_id", lvhubSignalID).Str("symbol", req.Symbol).Msg("send to lvtrade failed")
		return lvhubSignalID, err
	}

	if b.store != nil {
		if err := b.store.UpdateOutboundStatus(ctx, lvhubSignalID, "sent", "", ""); err != nil {
			b.log.Warn().Err(err).Msg("update outbound status failed")
		}
	}
	b.log.Info().Int("lvhub_signal_id", lvhubSignalID).Bool("dry_run", dryRun).Msg("signal sent to lvtrade")
	return lvhubSignalID, nil
}

func (b *LVTradeBridge) postPayloadWithRetry(ctx context.Context, payload OutboundSignal) error {
	raw, err := json.Marshal(payload)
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
		if key := b.currentAPIKey(); key != "" {
			req.Header.Set("X-API-Key", key)
		}
		resp, doErr := b.httpClient.Do(req)
		if doErr == nil {
			body, _ := io.ReadAll(resp.Body) // best effort: only used in the error text
			_ = resp.Body.Close()            // response already read: nothing to do if Close fails
			if resp.StatusCode < 400 {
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
	return lastErr
}

func (b *LVTradeBridge) currentAPIKey() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.apiKey
}
