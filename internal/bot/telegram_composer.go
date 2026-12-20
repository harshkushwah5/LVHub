package bot

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/composer"
)

// cmdStrategies answers /strategies.
func (b *Bot) cmdStrategies(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Strategies unavailable"
	}
	strats, err := b.store.GetActiveStrategies(ctx)
	if err != nil || len(strats) == 0 {
		return "No active generated strategies."
	}
	var sb strings.Builder
	sb.WriteString("Active Strategies:\n")
	for _, s := range strats {
		sb.WriteString(fmt.Sprintf("- #%d %s [%s] (%s)\n", s.ID, s.Name, s.Status, s.CreatedBy))
	}
	return sb.String()
}

// cmdStrategy answers /strategy.
func (b *Bot) cmdStrategy(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil || len(parts) < 2 {
		return "Usage: /strategy <id>"
	}
	id, err := strconv.Atoi(parts[1])
	if err != nil || id <= 0 {
		return "Invalid strategy ID"
	}
	s, err := b.store.GetStrategyByID(ctx, id)
	if err != nil || s == nil {
		return fmt.Sprintf("Strategy #%d not found.", id)
	}
	return fmt.Sprintf("Strategy #%d %s [%s]: %s\nSpec: %s", s.ID, s.Name, s.Status, s.Description, string(s.Spec))
}

// cmdLeaderboard answers /leaderboard.
func (b *Bot) cmdLeaderboard(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Leaderboard unavailable"
	}
	days := 30
	if len(parts) >= 2 {
		if d, err := strconv.Atoi(parts[1]); err == nil && d > 0 {
			days = d
		}
	}
	board, err := b.store.GetStrategyLeaderboard(ctx, time.Now().UTC().AddDate(0, 0, -days), 1)
	if err != nil || len(board) == 0 {
		return fmt.Sprintf("No strategy leaderboard data in last %dd.", days)
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Strategy Leaderboard (%dd):\n", days))
	for i, p := range board {
		if i >= 10 {
			break
		}
		sb.WriteString(fmt.Sprintf("%d. %s [%s]: trades=%d win=%.1f%% edge=%+.1f%% PnL=₹%.2f\n",
			i+1, p.StrategyName, p.Status, p.PaperTrades, p.WinRate*100, p.BaselineDelta*100, p.TotalPnL))
	}
	return sb.String()
}

// cmdRetire answers /retire.
func (b *Bot) cmdRetire(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil || len(parts) < 3 {
		return "Usage: /retire <id> <reason>"
	}
	id, err := strconv.Atoi(parts[1])
	if err != nil || id <= 0 {
		return "Invalid strategy ID"
	}
	reason := strings.Join(parts[2:], " ")
	if err := b.store.UpdateStrategyStatus(ctx, id, "retired", reason); err != nil {
		return "Failed retiring strategy: " + err.Error()
	}
	if b.audit != nil {
		b.audit.Record(ctx, "composer_retire", fmt.Sprintf("telegram:%d", chatID), strconv.Itoa(id), map[string]any{"reason": reason}, "ok")
	}
	return fmt.Sprintf("Retired strategy #%d: %s", id, reason)
}

// cmdPromote answers /promote.
func (b *Bot) cmdPromote(ctx context.Context, chatID int64, parts []string) string {
	if b.promoter == nil || len(parts) < 2 {
		return "Usage: /promote <id>"
	}
	id, err := strconv.Atoi(parts[1])
	if err != nil || id <= 0 {
		return "Invalid strategy ID"
	}
	if err := b.promoter.PromoteToLive(ctx, id); err != nil {
		return "Promote failed: " + err.Error()
	}
	if b.audit != nil {
		b.audit.Record(ctx, "composer_promote", fmt.Sprintf("telegram:%d", chatID), strconv.Itoa(id), nil, "ok")
	}
	return fmt.Sprintf("Promoted strategy #%d to live.", id)
}

// cmdComposer answers /composer.
func (b *Bot) cmdComposer(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Composer unavailable"
	}
	sub := "status"
	if len(parts) >= 2 {
		sub = strings.ToLower(parts[1])
	}
	switch sub {
	case "pause":
		reason := "paused via telegram"
		if len(parts) >= 3 {
			reason = strings.Join(parts[2:], " ")
		}
		ctrls, ctrlsErr := b.store.GetControls(ctx)
		if ctrlsErr != nil {
			log.Warn().Err(ctrlsErr).Msg("get controls failed")
		}
		autoProm := ctrls != nil && ctrls.AutoPromotionEnabled
		if err := b.store.UpdateControls(ctx, false, autoProm, reason, fmt.Sprintf("telegram:%d", chatID)); err != nil {
			log.Warn().Err(err).Msg("update controls failed")
		}
		return "Composer auto-generation paused: " + reason
	case "resume":
		ctrls, ctrlsErr := b.store.GetControls(ctx)
		if ctrlsErr != nil {
			log.Warn().Err(ctrlsErr).Msg("get controls failed")
		}
		autoProm := ctrls != nil && ctrls.AutoPromotionEnabled
		if err := b.store.UpdateControls(ctx, true, autoProm, "", fmt.Sprintf("telegram:%d", chatID)); err != nil {
			log.Warn().Err(err).Msg("update controls failed")
		}
		return "Composer auto-generation resumed."
	case "enable_auto_promote":
		ctrls, ctrlsErr := b.store.GetControls(ctx)
		if ctrlsErr != nil {
			log.Warn().Err(ctrlsErr).Msg("get controls failed")
		}
		autoGen := ctrls == nil || ctrls.AutoGenerationEnabled
		if err := b.store.UpdateControls(ctx, autoGen, true, "", fmt.Sprintf("telegram:%d", chatID)); err != nil {
			log.Warn().Err(err).Msg("update controls failed")
		}
		return "Composer auto-promotion ENABLED (requires Telegram confirmation per candidate)."
	case "disable_auto_promote":
		ctrls, ctrlsErr := b.store.GetControls(ctx)
		if ctrlsErr != nil {
			log.Warn().Err(ctrlsErr).Msg("get controls failed")
		}
		autoGen := ctrls == nil || ctrls.AutoGenerationEnabled
		if err := b.store.UpdateControls(ctx, autoGen, false, "", fmt.Sprintf("telegram:%d", chatID)); err != nil {
			log.Warn().Err(err).Msg("update controls failed")
		}
		return "Composer auto-promotion DISABLED."
	default:
		ctrls, ctrlsErr := b.store.GetControls(ctx)
		if ctrlsErr != nil {
			log.Warn().Err(ctrlsErr).Msg("get controls failed")
		}
		weekCreated, weekCreatedErr := b.store.CountGenerationsInRange(ctx, time.Now().UTC().AddDate(0, 0, -7), time.Now().UTC())
		if weekCreatedErr != nil {
			log.Warn().Err(weekCreatedErr).Msg("count generations in range failed")
		}
		if ctrls == nil {
			return fmt.Sprintf("Composer: weekly_created=%d/20", weekCreated)
		}
		return fmt.Sprintf("Composer: auto_gen=%v, auto_promote=%v, weekly_created=%d/20",
			ctrls.AutoGenerationEnabled, ctrls.AutoPromotionEnabled, weekCreated)
	}
}

// cmdConfirmPromote answers /confirm_promote.
func (b *Bot) cmdConfirmPromote(ctx context.Context, chatID int64, parts []string) string {
	if b.autoPromoter == nil || len(parts) < 3 {
		return "Usage: /confirm_promote <id> <code>"
	}
	id, err := strconv.Atoi(parts[1])
	if err != nil || id <= 0 {
		return "Invalid strategy ID"
	}
	if err := b.autoPromoter.ConfirmPromote(ctx, id, parts[2], fmt.Sprintf("telegram:%d", chatID)); err != nil {
		return "Confirmation failed: " + err.Error()
	}
	return fmt.Sprintf("Strategy #%d auto-promotion confirmed and set to LIVE.", id)
}

// cmdLineage answers /lineage.
func (b *Bot) cmdLineage(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil || len(parts) < 2 {
		return "Usage: /lineage <id>"
	}
	id, err := strconv.Atoi(parts[1])
	if err != nil || id <= 0 {
		return "Invalid strategy ID"
	}
	all, err := b.store.ListStrategies(ctx, "all")
	if err != nil {
		return "Failed loading lineage: " + err.Error()
	}
	var children []string
	var parentInfo string
	for _, s := range all {
		if s.ID == id && s.ParentID != nil {
			parentInfo = fmt.Sprintf("parent=#%d", *s.ParentID)
		}
		if s.ParentID != nil && *s.ParentID == id {
			children = append(children, fmt.Sprintf("#%d(%s)", s.ID, s.Name))
		}
	}
	if parentInfo == "" {
		parentInfo = "root"
	}
	return fmt.Sprintf("Lineage #%d: %s | children=%v", id, parentInfo, children)
}

// cmdAttribution answers /attribution.
func (b *Bot) cmdAttribution(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Attribution unavailable"
	}
	period := "today"
	if len(parts) >= 2 {
		period = strings.ToLower(parts[1])
	}
	now := time.Now().UTC()
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if period == "week" {
		from = now.AddDate(0, 0, -7)
	} else if period == "month" {
		from = now.AddDate(0, 0, -30)
	}
	rows, err := b.store.GetAttributionRange(ctx, from, now)
	if err != nil || len(rows) == 0 {
		return fmt.Sprintf("No strategy attribution data for %s.", period)
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Attribution (%s):\n", period))
	for _, r := range rows {
		sb.WriteString(fmt.Sprintf("- %s: PnL=₹%.2f (%d trades, %d missed)\n",
			r.StrategyName, r.ContributedPnL, r.ContributedTrades, r.FiredWithoutTrade))
	}
	return sb.String()
}

// cmdHotPrimitives answers /hot_primitives.
func (b *Bot) cmdHotPrimitives(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Hot primitives unavailable"
	}
	days := 30
	if len(parts) >= 2 {
		if d, err := strconv.Atoi(parts[1]); err == nil && d > 0 {
			days = d
		}
	}
	board, boardErr := b.store.GetStrategyLeaderboard(ctx, time.Now().UTC().AddDate(0, 0, -days), 1)
	if boardErr != nil {
		log.Warn().Err(boardErr).Msg("get strategy leaderboard failed")
	}
	counts := make(map[string]int)
	for _, p := range board {
		if p.WinRate < 0.50 {
			continue
		}
		if st, err := b.store.GetStrategyByID(ctx, p.StrategyID); err == nil && st != nil {
			for _, prim := range composer.Primitives {
				if strings.Contains(string(st.Spec), prim.Name) {
					counts[prim.Name]++
				}
			}
		}
	}
	if len(counts) == 0 {
		return fmt.Sprintf("No hot primitives in last %dd.", days)
	}
	return fmt.Sprintf("Hot primitives (%dd): %v", days, counts)
}

// cmdOverfits answers /overfits.
func (b *Bot) cmdOverfits(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Overfit alerts unavailable"
	}
	alerts, err := b.store.GetOverfitAlerts(ctx, 10)
	if err != nil || len(alerts) == 0 {
		return "No overfitting alerts."
	}
	var sb strings.Builder
	sb.WriteString("Recent Overfit Alerts:\n")
	for _, a := range alerts {
		sb.WriteString(fmt.Sprintf("- #%d: train=%.1f%% recent=%.1f%% div=%.1f%% (%s)\n",
			a.StrategyID, a.TrainWinRate*100, a.RecentWinRate*100, a.DivergencePct*100, a.ActionTaken))
	}
	return sb.String()
}
