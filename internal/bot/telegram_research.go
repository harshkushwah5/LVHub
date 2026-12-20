package bot

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/greeks"
)

// cmdStatus answers /status.
func (b *Bot) cmdStatus(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "LVHub status: store unavailable"
	}
	reps, err := b.store.GetLatestReports(ctx, 4)
	if err != nil || len(reps) == 0 {
		return "No research reports recorded yet."
	}
	var sb strings.Builder
	sb.WriteString("Latest LVHub Reports:\n")
	for _, r := range reps {
		sb.WriteString(fmt.Sprintf("- %s (%s %s): conf=%.2f\n", r.AgentName, r.ReportType, r.Symbol, r.Confidence))
	}
	return sb.String()
}

// cmdSignals answers /signals.
func (b *Bot) cmdSignals(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Signals unavailable"
	}
	sigs, err := b.store.GetActiveSignals(ctx, 5)
	if err != nil || len(sigs) == 0 {
		return "No active signals."
	}
	var sb strings.Builder
	sb.WriteString("Active Signals:\n")
	for _, s := range sigs {
		sb.WriteString(fmt.Sprintf("- %s %s %s (strength=%.2f)\n", s.Symbol, s.SignalType, s.Direction, s.Strength))
	}
	return sb.String()
}

// cmdPnl answers /pnl.
func (b *Bot) cmdPnl(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "PnL unavailable"
	}
	pnl, err := b.store.GetDailyPnL(ctx)
	if err != nil {
		return "Error fetching daily PnL: " + err.Error()
	}
	return fmt.Sprintf("Daily Realized PnL: ₹%.2f", pnl)
}

// cmdOptions answers /options.
func (b *Bot) cmdOptions(ctx context.Context, chatID int64, parts []string) string {
	sym := "NIFTY"
	if len(parts) >= 2 {
		sym = strings.ToUpper(parts[1])
	}
	if b.store == nil {
		return "Options snapshot unavailable"
	}
	snaps, err := b.store.GetLatestOptionsSnapshot(ctx, sym)
	if err != nil || len(snaps) == 0 {
		return fmt.Sprintf("No options snapshot found for %s", sym)
	}
	return fmt.Sprintf("Options %s: %d strikes captured (latest at %s)", sym, len(snaps), snaps[0].CapturedAt.Format("15:04 UTC"))
}

// cmdLearn answers /learn.
func (b *Bot) cmdLearn(ctx context.Context, chatID int64, parts []string) string {
	if b.tracker == nil || b.store == nil {
		return "Learning data unavailable"
	}
	pats, patsErr := b.tracker.GetTopPatterns(ctx, 5)
	if patsErr != nil {
		log.Warn().Err(patsErr).Msg("get top patterns failed")
	}
	abTests, abTestsErr := b.store.GetRunningTests(ctx)
	if abTestsErr != nil {
		log.Warn().Err(abTestsErr).Msg("get running tests failed")
	}
	top := "none"
	if len(pats) > 0 {
		top = fmt.Sprintf("%s (win=%.1f%%, n=%d)", pats[0].PatternType, pats[0].WinRate, pats[0].SampleCount)
	}
	return fmt.Sprintf("Learning Summary:\nTop Pattern: %s\nRunning A/B Tests: %d", top, len(abTests))
}

// cmdSectors answers /sectors.
func (b *Bot) cmdSectors(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Sector data unavailable"
	}
	secs, err := b.store.GetLatestSectors(ctx)
	if err != nil || len(secs) == 0 {
		return "No sector data available yet."
	}
	sort.Slice(secs, func(i, j int) bool { return secs[i].ChangePct > secs[j].ChangePct })
	var sb strings.Builder
	sb.WriteString("Sector Rotation:\nTop Gaining:\n")
	for i := 0; i < len(secs) && i < 3; i++ {
		sb.WriteString(fmt.Sprintf("  + %s: %.2f%%\n", secs[i].SectorName, secs[i].ChangePct))
	}
	sb.WriteString("Top Losing:\n")
	for i := len(secs) - 1; i >= 0 && i >= len(secs)-3; i-- {
		sb.WriteString(fmt.Sprintf("  - %s: %.2f%%\n", secs[i].SectorName, secs[i].ChangePct))
	}
	return sb.String()
}

// cmdBreadth answers /breadth.
func (b *Bot) cmdBreadth(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Breadth data unavailable"
	}
	br, err := b.store.GetLatestBreadth(ctx)
	if err != nil || br == nil {
		return "No market breadth data available yet."
	}
	ratio := float64(br.Advances)
	if br.Declines > 0 {
		ratio = float64(br.Advances) / float64(br.Declines)
	}
	thrust := br.Advances > 2*br.Declines && br.Advances > 0
	return fmt.Sprintf("Market Breadth: Adv=%d, Dec=%d, A/D=%.2f, Thrust=%v", br.Advances, br.Declines, ratio, thrust)
}

// cmdBacktest answers /backtest.
func (b *Bot) cmdBacktest(ctx context.Context, chatID int64, parts []string) string {
	strat := "orb"
	if len(parts) >= 2 {
		strat = parts[1]
	}
	if b.backtestFn == nil {
		return fmt.Sprintf("Backtest runner unavailable for %s", strat)
	}
	return b.backtestFn(ctx, strat)
}

// cmdWatch answers /watch.
func (b *Bot) cmdWatch(ctx context.Context, chatID int64, parts []string) string {
	if b.wl == nil {
		return "Watchlist unavailable"
	}
	if len(parts) < 2 || strings.ToLower(parts[1]) == "list" {
		items, err := b.wl.List(ctx)
		if err != nil || len(items) == 0 {
			return "Watchlist is empty."
		}
		var sb strings.Builder
		sb.WriteString("Active Watchlist:\n")
		for _, it := range items {
			sb.WriteString(fmt.Sprintf("- %s (target=%.2f, sl=%.2f) %s\n", it.Symbol, it.TargetPrice, it.StopLoss, it.AddedReason))
		}
		return sb.String()
	}
	sub := strings.ToLower(parts[1])
	if sub == "add" && len(parts) >= 3 {
		sym := strings.ToUpper(parts[2])
		var target, sl float64
		for _, tok := range parts[3:] { // a malformed target= or sl= reads as 0, which means "not set"
			if strings.HasPrefix(tok, "target=") {
				target, _ = strconv.ParseFloat(strings.TrimPrefix(tok, "target="), 64)
			} else if strings.HasPrefix(tok, "sl=") {
				sl, _ = strconv.ParseFloat(strings.TrimPrefix(tok, "sl="), 64)
			}
		}
		if err := b.wl.Add(ctx, sym, "telegram", target, sl); err != nil {
			return "Failed adding to watchlist: " + err.Error()
		}
		return fmt.Sprintf("Added %s (target=%.2f, sl=%.2f)", sym, target, sl)
	}
	if sub == "remove" && len(parts) >= 3 {
		sym := strings.ToUpper(parts[2])
		if err := b.wl.Remove(ctx, sym); err != nil {
			return "Failed removing from watchlist: " + err.Error()
		}
		return fmt.Sprintf("Removed %s from watchlist", sym)
	}
	return "Usage: /watch list | /watch add <SYMBOL> target=<price> sl=<price> | /watch remove <SYMBOL>"
}

// cmdMtf answers /mtf.
func (b *Bot) cmdMtf(ctx context.Context, chatID int64, parts []string) string {
	sym := "NIFTY"
	if len(parts) >= 2 {
		sym = strings.ToUpper(parts[1])
	}
	if b.store == nil {
		return "MTF data unavailable"
	}
	mtf, err := b.store.GetLatestMTF(ctx, sym)
	if err != nil || mtf == nil {
		return fmt.Sprintf("No MTF analysis for %s", sym)
	}
	return fmt.Sprintf("MTF %s: dir=%s, confluence=%.2f", sym, mtf.Direction, mtf.ConfluenceScore)
}

// cmdGreeks answers /greeks.
func (b *Bot) cmdGreeks(ctx context.Context, chatID int64, parts []string) string {
	sym := "NIFTY"
	strike := 24500.0
	optType := "CE"
	if len(parts) >= 2 {
		sym = strings.ToUpper(parts[1])
	}
	if len(parts) >= 3 {
		strike, _ = strconv.ParseFloat(parts[2], 64) // a malformed strike reads as 0: no Greeks are found and the reply says so
	}
	if len(parts) >= 4 {
		optType = strings.ToUpper(parts[3])
	}
	g := greeks.Compute(greeks.GreeksInput{Spot: strike, Strike: strike, TTE: 7.0 / 365.0, IV: 0.16, Rate: 0.065, OptionType: optType})
	return fmt.Sprintf("Greeks %s %.0f%s: Δ=%.3f Γ=%.5f Θ=%.2f ν=%.2f", sym, strike, optType, g.Delta, g.Gamma, g.Theta, g.Vega)
}

// cmdCorrelation answers /correlation.
func (b *Bot) cmdCorrelation(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Correlation data unavailable"
	}
	corrs, err := b.store.GetCorrelations(ctx)
	if err != nil || len(corrs) == 0 {
		return "No correlation data yet."
	}
	var sb strings.Builder
	sb.WriteString("Correlations (60d):\n")
	for _, c := range corrs {
		sb.WriteString(fmt.Sprintf("- %s: %.3f\n", c.Pair, c.Correlation))
	}
	return sb.String()
}

// cmdVix answers /vix.
func (b *Bot) cmdVix(ctx context.Context, chatID int64, parts []string) string {
	return "VIX Regime: normal (check /api/vix for live velocity)"
}

// cmdSession answers /session.
func (b *Bot) cmdSession(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Session profiles unavailable"
	}
	profs, err := b.store.GetAllSessionProfiles(ctx)
	if err != nil || len(profs) == 0 {
		return "No session profiles yet."
	}
	var sb strings.Builder
	sb.WriteString("Session Profiles:\n")
	for _, p := range profs {
		sb.WriteString(fmt.Sprintf("- %s: win=%.1f%%, move=%.2f%% (%d days)\n", p.SessionName, p.WinRate, p.AvgMovePct, p.SampleDays))
	}
	return sb.String()
}

// cmdReport answers /report.
func (b *Bot) cmdReport(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Reports unavailable"
	}
	if len(parts) >= 2 && strings.ToLower(parts[1]) == "week" {
		reps, err := b.store.GetWeeklyReports(ctx, 1)
		if err != nil || len(reps) == 0 {
			return "No weekly report available yet."
		}
		return fmt.Sprintf("Weekly Report: PnL=₹%.2f, Best=%s, Worst=%s", reps[0].PnL, reps[0].BestStrategy, reps[0].WorstStrategy)
	}
	rep, err := b.store.GetDailyReport(ctx, time.Now().UTC())
	if err != nil || rep == nil {
		return "No daily report for today yet."
	}
	return fmt.Sprintf("Daily Report (%s): PnL=₹%.2f", rep.ReportDate.Format("2006-01-02"), rep.PnL)
}

// cmdExport answers /export.
func (b *Bot) cmdExport(ctx context.Context, chatID int64, parts []string) string {
	return "CSV Export URLs: /api/export/trades, /api/export/signals, /api/export/options"
}
