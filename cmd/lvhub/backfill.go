package main

import (
	"context"
	"flag"
	"os"
	"time"

	"github.com/harshkushwah5/LVHub/internal/backfill"
	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/rs/zerolog/log"
)

// backfillHistory runs one backfill job type (flags after the subcommand) and exits.
func backfillHistory(ctx context.Context, cfg *config.Config, store *storage.Store, angelClient *clients.AngelClient) {
	fs := flag.NewFlagSet("backfill", flag.ExitOnError)
	jobType := fs.String("type", "all", "candles|bhavcopy|vix|sector|iv-compute|all|lvtrade-import")
	symbol := fs.String("symbol", "NIFTY", "symbol")
	timeframeStr := fs.String("tf", "ONE_DAY", "ONE_MINUTE|FIVE_MINUTE|FIFTEEN_MINUTE|ONE_DAY")
	fromStr := fs.String("from", "", "YYYY-MM-DD")
	toStr := fs.String("to", "", "YYYY-MM-DD")
	lvPath := fs.String("lvtrade-path", cfg.LVTradeDataPath, "Absolute path to LVTrade data folder")
	_ = fs.Parse(os.Args[2:]) // ExitOnError: Parse exits on a bad flag

	if *jobType == "lvtrade-import" {
		if *lvPath == "" {
			log.Fatal().Msg("--lvtrade-path required for lvtrade-import")
		}
		imp := backfill.NewLVTradeImporter(store, *lvPath, log.Logger)
		res, err := imp.ImportAll(ctx)
		if err != nil {
			log.Fatal().Err(err).Msg("lvtrade import failed")
		}
		log.Info().
			Int("history_files", res.HistoryCandles.FilesScanned).
			Int("history_inserted", res.HistoryCandles.RowsInserted).
			Int("shadow_inserted", res.ShadowCandles.RowsInserted).
			Int("fii_dii_inserted", res.FIIDII.RowsInserted).
			Int("option_obs_inserted", res.OptionObs.RowsInserted).
			Msg("lvtrade import summary")
		return
	}

	to := time.Now().UTC()
	if *toStr != "" {
		if parsed, pErr := time.Parse("2006-01-02", *toStr); pErr == nil {
			to = parsed
		}
	}
	from := to.AddDate(0, 0, -180)
	if *fromStr != "" {
		if parsed, pErr := time.Parse("2006-01-02", *fromStr); pErr == nil {
			from = parsed
		}
	}

	if *jobType != "iv-compute" {
		sched := backfill.NewScheduler(store, angelClient, nil, log.Logger)
		if *jobType == "all" {
			if _, err := sched.EnqueueJob(ctx, "candles", "NIFTY", "ONE_DAY", from, to); err != nil {
				log.Warn().Err(err).Msg("enqueue job failed")
			}
			if _, err := sched.EnqueueJob(ctx, "candles", "NIFTY", "FIFTEEN_MINUTE", from, to); err != nil {
				log.Warn().Err(err).Msg("enqueue job failed")
			}
			if _, err := sched.EnqueueJob(ctx, "candles", "NIFTY", "FIVE_MINUTE", from, to); err != nil {
				log.Warn().Err(err).Msg("enqueue job failed")
			}
			if _, err := sched.EnqueueJob(ctx, "candles", "BANKNIFTY", "ONE_DAY", from, to); err != nil {
				log.Warn().Err(err).Msg("enqueue job failed")
			}
			if _, err := sched.EnqueueJob(ctx, "candles", "BANKNIFTY", "FIFTEEN_MINUTE", from, to); err != nil {
				log.Warn().Err(err).Msg("enqueue job failed")
			}
			if _, err := sched.EnqueueJob(ctx, "candles", "BANKNIFTY", "FIVE_MINUTE", from, to); err != nil {
				log.Warn().Err(err).Msg("enqueue job failed")
			}
			if _, err := sched.EnqueueJob(ctx, "vix", "INDIAVIX", "ONE_DAY", from, to); err != nil {
				log.Warn().Err(err).Msg("enqueue job failed")
			}
			if _, err := sched.EnqueueJob(ctx, "sector", "", "ONE_DAY", from, to); err != nil {
				log.Warn().Err(err).Msg("enqueue job failed")
			}
			if _, err := sched.EnqueueJob(ctx, "bhavcopy", "", "DAILY_EOD", from, to); err != nil {
				log.Warn().Err(err).Msg("enqueue job failed")
			}
		} else if *jobType != "" {
			if _, err := sched.EnqueueJob(ctx, *jobType, *symbol, *timeframeStr, from, to); err != nil {
				log.Warn().Err(err).Msg("enqueue job failed")
			}
		}
		if err := sched.RunPending(ctx); err != nil {
			log.Fatal().Err(err).Msg("backfill failed")
		}
	}

	if *jobType == "bhavcopy" || *jobType == "iv-compute" || *jobType == "all" {
		ivc := backfill.NewIVComputer(store, log.Logger)
		for {
			n, ivErr := ivc.ComputeMissingIV(ctx)
			if ivErr != nil || n == 0 {
				break
			}
			log.Info().Int("computed", n).Msg("iv batch computed")
		}
	}
	log.Info().Msg("backfill done")
}
