package bot

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/backfill"
	"github.com/rs/zerolog"
)

// cmdBackfillStatus answers /backfill_status.
func (b *Bot) cmdBackfillStatus(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Backfill status unavailable"
	}
	jobs, err := b.store.ListBackfillJobs(ctx, "all")
	if err != nil || len(jobs) == 0 {
		return "No backfill jobs recorded."
	}
	var sb strings.Builder
	sb.WriteString("Backfill Jobs:\n")
	for i, j := range jobs {
		if i >= 10 {
			break
		}
		sb.WriteString(fmt.Sprintf("- #%d %s %s/%s [%s] stored=%d\n", j.ID, j.JobType, j.Symbol, j.Timeframe, j.Status, j.RowsStored))
	}
	return sb.String()
}

// cmdBackfillRun answers /backfill_run.
func (b *Bot) cmdBackfillRun(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Backfill unavailable"
	}
	days := 180
	to := time.Now().UTC()
	sched := backfill.NewScheduler(b.store, b.angel, nil, zerolog.Nop())
	if len(parts) >= 2 && strings.ToLower(parts[1]) == "candles" && len(parts) >= 4 {
		sym := strings.ToUpper(parts[2])
		tf := strings.ToUpper(parts[3])
		if tf == "5M" {
			tf = "FIVE_MINUTE"
		} else if tf == "15M" {
			tf = "FIFTEEN_MINUTE"
		} else if tf == "1D" {
			tf = "ONE_DAY"
		}
		if len(parts) >= 5 {
			if d, err := strconv.Atoi(parts[4]); err == nil && d > 0 {
				days = d
			}
		}
		if _, err := sched.EnqueueJob(ctx, "candles", sym, tf, to.AddDate(0, 0, -days), to); err != nil {
			log.Warn().Err(err).Msg("enqueue job failed")
		}
	} else {
		if len(parts) >= 3 {
			if d, err := strconv.Atoi(parts[2]); err == nil && d > 0 {
				days = d
			}
		}
		from := to.AddDate(0, 0, -days)
		if _, err := sched.EnqueueJob(ctx, "candles", "NIFTY", "ONE_DAY", from, to); err != nil {
			log.Warn().Err(err).Msg("enqueue job failed")
		}
		if _, err := sched.EnqueueJob(ctx, "candles", "BANKNIFTY", "ONE_DAY", from, to); err != nil {
			log.Warn().Err(err).Msg("enqueue job failed")
		}
		if _, err := sched.EnqueueJob(ctx, "vix", "INDIAVIX", "ONE_DAY", from, to); err != nil {
			log.Warn().Err(err).Msg("enqueue job failed")
		}
		if _, err := sched.EnqueueJob(ctx, "bhavcopy", "", "DAILY_EOD", from, to); err != nil {
			log.Warn().Err(err).Msg("enqueue job failed")
		}
	}
	go func() {
		if err := sched.RunPending(context.Background()); err != nil {
			log.Warn().Err(err).Msg("backfill run failed")
		}
	}()
	return fmt.Sprintf("Enqueued backfill (%dd) in background.", days)
}

// cmdBackfillIv answers /backfill_iv.
func (b *Bot) cmdBackfillIv(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "Backfill IV unavailable"
	}
	ivc := backfill.NewIVComputer(b.store, zerolog.Nop())
	n, err := ivc.ComputeMissingIV(ctx)
	if err != nil {
		return "IV compute failed: " + err.Error()
	}
	return fmt.Sprintf("Computed implied volatility for %d EOD option rows.", n)
}

// cmdLvtradeImport answers /lvtrade_import.
func (b *Bot) cmdLvtradeImport(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "LVTrade import unavailable"
	}
	lvPath := strings.TrimSpace(os.Getenv("LVTRADE_DATA_PATH"))
	if lvPath == "" {
		lvPath = "D:/harsh/Trade tool/data"
	}
	imp := backfill.NewLVTradeImporter(b.store, lvPath, zerolog.Nop())
	go func() {
		if _, err := imp.ImportAll(context.Background()); err != nil {
			log.Warn().Err(err).Msg("lvtrade import failed")
		}
	}()
	return fmt.Sprintf("Started LVTrade local import from %s in background.", lvPath)
}

// cmdLvtradeStatus answers /lvtrade_status.
func (b *Bot) cmdLvtradeStatus(ctx context.Context, chatID int64, parts []string) string {
	if b.store == nil {
		return "LVTrade import status unavailable"
	}
	rows, err := b.store.GetRecentLVTradeImports(ctx, 10)
	if err != nil || len(rows) == 0 {
		return "No LVTrade imports recorded."
	}
	var sb strings.Builder
	sb.WriteString("Recent LVTrade Imports:\n")
	return sb.String()
}
