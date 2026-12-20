package bot

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/rs/zerolog/log"
)

// cmdKillswitch answers /killswitch.
func (b *Bot) cmdKillswitch(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Risk state unavailable"
	}
	if len(parts) >= 2 && strings.ToLower(parts[1]) == "reset" {
		reason := "telegram reset"
		if len(parts) >= 3 {
			reason = strings.Join(parts[2:], " ")
		}
		n, _ := rand.Int(rand.Reader, big.NewInt(900000)) // crypto/rand does not fail since Go 1.24
		code := fmt.Sprintf("%06d", n.Int64()+100000)
		b.mu.Lock()
		b.challenges[chatID] = killswitchChallenge{
			code:      code,
			reason:    reason,
			expiresAt: time.Now().UTC().Add(60 * time.Second),
		}
		b.mu.Unlock()
		log.Info().Int64("chat_id", chatID).Msg("kill switch reset challenge issued")
		if b.audit != nil {
			b.audit.Record(ctx, "killswitch_reset_challenge", fmt.Sprintf("telegram:%d", chatID), "kill_switch", map[string]any{"reason": reason}, "ok")
		}
		return fmt.Sprintf("Confirm within 60s with: /killswitch confirm %s", code)
	}
	if len(parts) >= 3 && strings.ToLower(parts[1]) == "confirm" {
		code := strings.TrimSpace(parts[2])
		b.mu.Lock()
		ch, ok := b.challenges[chatID]
		if ok {
			delete(b.challenges, chatID)
		}
		b.mu.Unlock()
		if !ok || time.Now().UTC().After(ch.expiresAt) || ch.code != code {
			log.Warn().Int64("chat_id", chatID).Msg("invalid or expired kill switch confirmation code")
			if b.audit != nil {
				b.audit.Record(ctx, "killswitch_reset", fmt.Sprintf("telegram:%d", chatID), "kill_switch", map[string]any{"reason": "invalid_or_expired_code"}, "denied")
			}
			return "Invalid or expired confirmation code."
		}
		if err := b.store.UpsertRiskState(ctx, time.Now().UTC(), storage.RiskState{KillSwitchActive: false, KillSwitchReason: "telegram reset: " + ch.reason}); err != nil {
			log.Warn().Err(err).Msg("upsert risk state failed")
		}
		log.Info().Int64("chat_id", chatID).Str("reason", ch.reason).Msg("kill switch reset confirmed")
		if b.audit != nil {
			b.audit.Record(ctx, "killswitch_reset", fmt.Sprintf("telegram:%d", chatID), "kill_switch", map[string]any{"reason": ch.reason}, "ok")
		}
		return "Kill switch reset: " + ch.reason
	}
	rs, err := b.store.GetRiskState(ctx, time.Now().UTC())
	if err != nil || rs == nil {
		return "Kill Switch: INACTIVE"
	}
	return fmt.Sprintf("Kill Switch: active=%v (%s) | DD=%.2f%%", rs.KillSwitchActive, rs.KillSwitchReason, rs.DrawdownPct)
}
