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

	"github.com/harshkushwah5/LVHub/internal/audit"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// OutboundStore abstracts storage operations for LVTradeBridge.
type OutboundStore interface {
	InsertOutboundSignal(ctx context.Context, out storage.LVTradeOutbound) (int, error)
	UpdateOutboundStatus(ctx context.Context, lvhubSignalID int, status, orderID, errMsg string) error
	InsertReport(ctx context.Context, agentName, reportType, symbol string, data map[string]interface{}, confidence float64) (int64, error)
}

// OutboundSignal is the Day 8 full-loop payload sent to LVTrade /api/shadow-signal.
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
	store         OutboundStore
	sleepFn       func(time.Duration)
	audit         *audit.Logger
	callbackURL   string
	apiKey        string
	enabled       bool
	dryRun        bool
	log           zerolog.Logger
	mu            sync.Mutex
	sentSignalIDs map[int64]bool
	onMode        func(enabled, dryRun bool)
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
		baseURL:       strings.TrimRight(baseURL, "/"),
		httpClient:    httpClient,
		store:         store,
		sleepFn:       time.Sleep,
		dryRun:        true,
		sentSignalIDs: make(map[int64]bool),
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

// SendSignal persists an outbound record to lvtrade_outbound and POSTs OutboundSignal with retries.
func (b *LVTradeBridge) SendSignal(ctx context.Context, sig storage.OptionsSignal, paperPositionID int) (int, error) {
	return b.SendCandidate(ctx, OutboundRequest{
		SourceOptionsSignalID: sig.ID,
		SourcePaperPositionID: paperPositionID,
		Symbol:                sig.Symbol,
		Direction:             sig.Direction,
		Strategy:              "options_consensus",
		OptionType:            sig.Direction,
		Strike:                sig.Strike,
		Expiry:                sig.Expiry,
		EntryPrice:            sig.Premium,
		StopLoss:              sig.StopLoss,
		Target:                sig.Premium + 2*(sig.Premium-sig.StopLoss),
		Lots:                  1,
		Confidence:            sig.Confidence,
	})
}

// SendCandidate is the full-loop send: it records the outbound row, then POSTs a payload that carries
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
			_ = b.store.UpdateOutboundStatus(ctx, lvhubSignalID, "timeout", "", err.Error())
		}
		b.log.Error().Err(err).Int("lvhub_signal_id", lvhubSignalID).Str("symbol", req.Symbol).Msg("send to lvtrade failed")
		return lvhubSignalID, err
	}

	if b.store != nil {
		_ = b.store.UpdateOutboundStatus(ctx, lvhubSignalID, "sent", "", "")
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
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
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

// AttachAudit attaches an append-only audit logger to LVTradeBridge.
func (b *LVTradeBridge) AttachAudit(al *audit.Logger) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.audit = al
}

// SendShadowSignal POSTs {LVTRADE_BASE_URL}/api/shadow-signal with 3 retries (1s/2s/4s backoff) and logs to DB.
//
// Deprecated: this legacy payload has no lvhub_signal_id, callback_url, idempotency_key or dry_run,
// so LVTrade rejects it with HTTP 400. Use SendCandidate (full loop) instead.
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
		if key := b.currentAPIKey(); key != "" {
			req.Header.Set("X-API-Key", key)
		}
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

func (b *LVTradeBridge) currentAPIKey() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.apiKey
}
