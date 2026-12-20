package bot

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// cmdBridgeStatus answers /bridge_status.
func (b *Bot) cmdBridgeStatus(ctx context.Context, chatID int64, parts []string) string {
	enabled, dryRun := false, true
	if b.lvBridge != nil {
		enabled, dryRun = b.lvBridge.Status()
	}
	var sentToday int
	if b.store != nil {
		now := time.Now().UTC()
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		if rows, err := b.store.GetOutboundSince(ctx, start); err == nil {
			sentToday = len(rows)
		}
	}
	return fmt.Sprintf("Bridge: enabled=%v, dry_run=%v, sent_today=%d", enabled, dryRun, sentToday)
}

// cmdBridgeEnable answers /bridge_enable.
func (b *Bot) cmdBridgeEnable(ctx context.Context, chatID int64, parts []string) string {
	if b.lvBridge == nil {
		return "Bridge unavailable"
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(900000)) // crypto/rand does not fail since Go 1.24
	code := fmt.Sprintf("%06d", n.Int64()+100000)
	b.mu.Lock()
	b.bridgeChallenges[chatID] = killswitchChallenge{code: code, reason: "enable", expiresAt: time.Now().UTC().Add(60 * time.Second)}
	b.mu.Unlock()
	return fmt.Sprintf("Confirm enabling bridge (dry_run=true) within 60s: /bridge_confirm %s", code)
}

// cmdBridgeLive answers /bridge_live.
func (b *Bot) cmdBridgeLive(ctx context.Context, chatID int64, parts []string) string {
	if b.lvBridge == nil {
		return "Bridge unavailable"
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(900000)) // crypto/rand does not fail since Go 1.24
	code := fmt.Sprintf("%06d", n.Int64()+100000)
	b.mu.Lock()
	b.bridgeChallenges[chatID] = killswitchChallenge{code: code, reason: "live", expiresAt: time.Now().UTC().Add(60 * time.Second)}
	b.mu.Unlock()
	return fmt.Sprintf("WARNING: Confirm turning DRY_RUN OFF within 60s: /bridge_confirm %s", code)
}

// cmdBridgeConfirm answers /bridge_confirm.
func (b *Bot) cmdBridgeConfirm(ctx context.Context, chatID int64, parts []string) string {
	if b.lvBridge == nil || len(parts) < 2 {
		return "Usage: /bridge_confirm <code>"
	}
	b.mu.Lock()
	ch, ok := b.bridgeChallenges[chatID]
	if ok {
		delete(b.bridgeChallenges, chatID)
	}
	b.mu.Unlock()
	if !ok || time.Now().UTC().After(ch.expiresAt) || ch.code != strings.TrimSpace(parts[1]) {
		return "Invalid or expired bridge confirmation code."
	}
	if ch.reason == "enable" {
		b.lvBridge.SetEnabled(true)
		b.lvBridge.SetDryRun(true)
		return "Bridge ENABLED (dry_run=true)."
	}
	if ch.reason == "live" {
		b.lvBridge.SetDryRun(false)
		return "Bridge DRY_RUN=false (LIVE signal sends active)."
	}
	return "Unknown bridge action."
}

// cmdBridgeDisable answers /bridge_disable.
func (b *Bot) cmdBridgeDisable(ctx context.Context, chatID int64, parts []string) string {
	if b.lvBridge == nil {
		return "Bridge unavailable"
	}
	b.lvBridge.SetEnabled(false)
	return "Bridge DISABLED."
}

// cmdBridgeDryrun answers /bridge_dryrun.
func (b *Bot) cmdBridgeDryrun(ctx context.Context, chatID int64, parts []string) string {
	if b.lvBridge == nil {
		return "Bridge unavailable"
	}
	b.lvBridge.SetDryRun(true)
	return "Bridge set to DRY_RUN=true."
}

// cmdOutbound answers /outbound.
func (b *Bot) cmdOutbound(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Outbound unavailable"
	}
	now := time.Now().UTC()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	rows, err := b.store.GetOutboundSince(ctx, start)
	if err != nil || len(rows) == 0 {
		return "No outbound signals today."
	}
	var sb strings.Builder
	sb.WriteString("Today's Outbound Signals:\n")
	for _, r := range rows {
		sb.WriteString(fmt.Sprintf("- #%d %s %s [%s] order=%s\n", r.LVHubSignalID, r.Symbol, r.Direction, r.Status, r.LVTradeOrderID))
	}
	return sb.String()
}

// cmdCallbacks answers /callbacks.
func (b *Bot) cmdCallbacks(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Callbacks unavailable"
	}
	now := time.Now().UTC()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	rows, err := b.store.GetCallbacksSince(ctx, start)
	if err != nil || len(rows) == 0 {
		return "No callbacks received today."
	}
	var sb strings.Builder
	sb.WriteString("Today's Callbacks:\n")
	for _, r := range rows {
		sb.WriteString(fmt.Sprintf("- sig=#%d %s applied=%v\n", r.LVHubSignalID, r.CallbackType, r.Applied))
	}
	return sb.String()
}
