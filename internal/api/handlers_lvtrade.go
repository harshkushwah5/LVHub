package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// CallbackStore abstracts storage operations for LVTradeCallbackHandler.
type CallbackStore interface {
	StoreCallback(ctx context.Context, lvhubSignalID int, cbType string, payload []byte, idemKey string) (int64, bool, error)
	MarkCallbackApplied(ctx context.Context, cbID int64) error
	MarkCallbackApplyError(ctx context.Context, cbID int64, errMsg string) error
	GetOutboundByLVHubID(ctx context.Context, lvhubSignalID int) (*storage.LVTradeOutbound, error)
	UpdateOutboundStatus(ctx context.Context, lvhubSignalID int, status, orderID, errMsg string) error
	ClosePaperPositionWithReality(ctx context.Context, positionID int, exitPremium, realizedPnL float64, reason string, closedAt time.Time) error
	InsertPatternObservation(ctx context.Context, patternType string, conditions map[string]any, outcome string, pnl float64) error
	UpdateRiskStateWithTrade(ctx context.Context, tradeTime time.Time, pnl float64) error
}

// LVTradeCallbackRequest represents an inbound callback from LVTrade.
type LVTradeCallbackRequest struct {
	LVHubSignalID  int       `json:"lvhub_signal_id"`
	Type           string    `json:"type"`
	IdempotencyKey string    `json:"idempotency_key"`
	LVTradeOrderID string    `json:"lvtrade_order_id,omitempty"`
	FillPrice      float64   `json:"fill_price,omitempty"`
	ExitPrice      float64   `json:"exit_price,omitempty"`
	PnL            float64   `json:"pnl,omitempty"`
	ExitReason     string    `json:"exit_reason,omitempty"`
	Reason         string    `json:"reason,omitempty"`
	Timestamp      time.Time `json:"timestamp"`
}

// LVTradeCallbackHandler processes idempotent callbacks from LVTrade.
type LVTradeCallbackHandler struct {
	store CallbackStore
	bus   *eventbus.EventBus
	log   zerolog.Logger
}

// NewLVTradeCallbackHandler constructs an LVTradeCallbackHandler.
func NewLVTradeCallbackHandler(store CallbackStore, bus *eventbus.EventBus, log zerolog.Logger) *LVTradeCallbackHandler {
	return &LVTradeCallbackHandler{store: store, bus: bus, log: log}
}

// HandleCallback handles POST /api/lvtrade/callback (service API key auth).
func (h *LVTradeCallbackHandler) HandleCallback(c *fiber.Ctx) error {
	var req LVTradeCallbackRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid body: " + err.Error()})
	}
	if req.LVHubSignalID == 0 || req.Type == "" || req.IdempotencyKey == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "lvhub_signal_id, type, and idempotency_key required"})
	}
	if h.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "callback store unavailable"})
	}

	payload, _ := json.Marshal(req) // plain data: Marshal cannot fail
	cbID, isNew, err := h.store.StoreCallback(c.Context(), req.LVHubSignalID, req.Type, payload, req.IdempotencyKey)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "store failed: " + err.Error()})
	}
	if !isNew {
		h.log.Info().Int("lvhub_signal_id", req.LVHubSignalID).Str("idem_key", req.IdempotencyKey).Msg("duplicate callback ignored")
		return c.JSON(fiber.Map{"ok": true, "duplicate": true})
	}

	if err := h.applyCallback(c.Context(), req); err != nil {
		if err := h.store.MarkCallbackApplyError(c.Context(), cbID, err.Error()); err != nil {
			h.log.Warn().Err(err).Msg("mark callback apply error failed")
		}
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "apply failed: " + err.Error()})
	}
	if err := h.store.MarkCallbackApplied(c.Context(), cbID); err != nil {
		h.log.Warn().Err(err).Msg("mark callback applied failed")
	}

	return c.JSON(fiber.Map{"ok": true, "callback_id": cbID})
}

func (h *LVTradeCallbackHandler) applyCallback(ctx context.Context, req LVTradeCallbackRequest) error {
	outbound, err := h.store.GetOutboundByLVHubID(ctx, req.LVHubSignalID)
	if err != nil || outbound == nil {
		return fmt.Errorf("outbound not found: %v", err)
	}

	switch req.Type {
	case "ack":
		return h.store.UpdateOutboundStatus(ctx, req.LVHubSignalID, "acked", req.LVTradeOrderID, "")
	case "fill":
		return h.store.UpdateOutboundStatus(ctx, req.LVHubSignalID, "executed", req.LVTradeOrderID, "")
	case "reject":
		return h.store.UpdateOutboundStatus(ctx, req.LVHubSignalID, "rejected", req.LVTradeOrderID, req.Reason)
	case "close":
		if err := h.store.UpdateOutboundStatus(ctx, req.LVHubSignalID, "closed", req.LVTradeOrderID, ""); err != nil {
			h.log.Warn().Err(err).Msg("update outbound status failed")
		}

		if outbound.SourcePaperPositionID > 0 {
			if err := h.store.ClosePaperPositionWithReality(ctx, outbound.SourcePaperPositionID,
				req.ExitPrice, req.PnL, "lvtrade_closed:"+req.ExitReason, req.Timestamp); err != nil {
				h.log.Warn().Err(err).Msg("close paper position with reality failed")
			}
		}

		conditions := map[string]any{
			"symbol":    outbound.Symbol,
			"direction": outbound.Direction,
			"strategy":  outbound.Strategy,
			"source":    "lvtrade_shadow", // LVTrade fills LVHub signals in its paper shadow book, never live
		}
		outcome := "loss"
		if req.PnL > 0 {
			outcome = "win"
		}
		if err := h.store.InsertPatternObservation(ctx, "lvtrade_trade", conditions, outcome, req.PnL); err != nil {
			h.log.Warn().Err(err).Msg("insert pattern observation failed")
		}
		if err := h.store.UpdateRiskStateWithTrade(ctx, req.Timestamp, req.PnL); err != nil {
			h.log.Warn().Err(err).Msg("update risk state with trade failed")
		}

		if h.bus != nil {
			if err := h.bus.Publish(ctx, eventbus.NewTradeClosedEvent(outbound.Symbol, req.PnL)); err != nil {
				h.log.Warn().Err(err).Msg("publish trade closed event failed")
			}
		}
		return nil
	default:
		return fmt.Errorf("unknown callback type: %s", req.Type)
	}
}

type bridgeChallenge struct {
	action    string
	code      string
	expiresAt time.Time
}

var (
	bridgeChallengeMu sync.Mutex
	bridgeChallenges  = make(map[string]bridgeChallenge)
)

func issueBridgeChallenge(action string) string {
	n, _ := rand.Int(rand.Reader, big.NewInt(900000)) // crypto/rand does not fail since Go 1.24
	code := fmt.Sprintf("%06d", n.Int64()+100000)
	bridgeChallengeMu.Lock()
	bridgeChallenges[action] = bridgeChallenge{action: action, code: code, expiresAt: time.Now().UTC().Add(60 * time.Second)}
	bridgeChallengeMu.Unlock()
	return code
}

func verifyBridgeChallenge(action, code string) bool {
	bridgeChallengeMu.Lock()
	defer bridgeChallengeMu.Unlock()
	ch, ok := bridgeChallenges[action]
	if !ok {
		return false
	}
	delete(bridgeChallenges, action)
	return !time.Now().UTC().After(ch.expiresAt) && ch.code == strings.TrimSpace(code)
}

// GetBridgeStatus handles GET /api/bridge/status.
func (h *Handlers) GetBridgeStatus(c *fiber.Ctx) error {
	enabled, dryRun := false, true
	if h.lvBridge != nil {
		enabled, dryRun = h.lvBridge.Status()
	}
	var sentToday, acked, rejected int
	if h.store != nil {
		now := time.Now().UTC()
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		if rows, err := h.store.GetOutboundSince(c.Context(), start); err == nil {
			sentToday = len(rows)
			for _, r := range rows {
				if r.Status == "acked" || r.Status == "executed" || r.Status == "closed" {
					acked++
				} else if r.Status == "rejected" || r.Status == "timeout" {
					rejected++
				}
			}
		}
	}
	return c.JSON(fiber.Map{
		"enabled":    enabled,
		"dry_run":    dryRun,
		"sent_today": sentToday,
		"acked":      acked,
		"rejected":   rejected,
	})
}

// PostBridgeEnable handles POST /api/bridge/enable (admin + confirm code).
func (h *Handlers) PostBridgeEnable(c *fiber.Ctx) error {
	var body struct {
		Code string `json:"code"`
	}
	_ = c.BodyParser(&body) // a missing or bad body has no code, which asks for a new confirmation code
	if body.Code == "" {
		code := issueBridgeChallenge("enable")
		return c.JSON(fiber.Map{"confirm_required": true, "code": code, "expires_in_sec": 60})
	}
	if !verifyBridgeChallenge("enable", body.Code) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid or expired confirmation code"})
	}
	if h.lvBridge != nil {
		h.lvBridge.SetEnabled(true)
		h.lvBridge.SetDryRun(true)
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "bridge_enable", "api:"+email, "lvtrade_bridge", map[string]any{"dry_run": true}, "ok")
	}
	return c.JSON(fiber.Map{"enabled": true, "dry_run": true})
}

// PostBridgeDisable handles POST /api/bridge/disable (admin, immediate).
func (h *Handlers) PostBridgeDisable(c *fiber.Ctx) error {
	if h.lvBridge != nil {
		h.lvBridge.SetEnabled(false)
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "bridge_disable", "api:"+email, "lvtrade_bridge", nil, "ok")
	}
	return c.JSON(fiber.Map{"enabled": false})
}

// PostBridgeLive handles POST /api/bridge/live (admin + confirm code -> dry_run=false).
func (h *Handlers) PostBridgeLive(c *fiber.Ctx) error {
	var body struct {
		Code string `json:"code"`
	}
	_ = c.BodyParser(&body) // a missing or bad body has no code, which asks for a new confirmation code
	if body.Code == "" {
		code := issueBridgeChallenge("live")
		return c.JSON(fiber.Map{"confirm_required": true, "code": code, "expires_in_sec": 60})
	}
	if !verifyBridgeChallenge("live", body.Code) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid or expired confirmation code"})
	}
	if h.lvBridge != nil {
		h.lvBridge.SetDryRun(false)
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "bridge_live", "api:"+email, "lvtrade_bridge", map[string]any{"dry_run": false}, "ok")
	}
	return c.JSON(fiber.Map{"dry_run": false})
}

// PostBridgeDryRun handles POST /api/bridge/dryrun (admin -> dry_run=true).
func (h *Handlers) PostBridgeDryRun(c *fiber.Ctx) error {
	if h.lvBridge != nil {
		h.lvBridge.SetDryRun(true)
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "bridge_dryrun", "api:"+email, "lvtrade_bridge", map[string]any{"dry_run": true}, "ok")
	}
	return c.JSON(fiber.Map{"dry_run": true})
}

// GetBridgeOutbound handles GET /api/bridge/outbound?since=today.
func (h *Handlers) GetBridgeOutbound(c *fiber.Ctx) error {
	if h.store == nil {
		return c.JSON(fiber.Map{"count": 0, "outbound": []any{}})
	}
	now := time.Now().UTC()
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if d, err := strconv.Atoi(c.Query("days", "0")); err == nil && d > 0 {
		since = now.AddDate(0, 0, -d)
	}
	rows, err := h.store.GetOutboundSince(c.Context(), since)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(rows), "outbound": rows})
}

// GetBridgeCallbacks handles GET /api/bridge/callbacks?since=today.
func (h *Handlers) GetBridgeCallbacks(c *fiber.Ctx) error {
	if h.store == nil {
		return c.JSON(fiber.Map{"count": 0, "callbacks": []any{}})
	}
	now := time.Now().UTC()
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if d, err := strconv.Atoi(c.Query("days", "0")); err == nil && d > 0 {
		since = now.AddDate(0, 0, -d)
	}
	rows, err := h.store.GetCallbacksSince(c.Context(), since)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(rows), "callbacks": rows})
}
