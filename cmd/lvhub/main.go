package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/api"
	"github.com/harshkushwah5/LVHub/internal/audit"
	"github.com/harshkushwah5/LVHub/internal/backfill"
	"github.com/harshkushwah5/LVHub/internal/bot"
	"github.com/harshkushwah5/LVHub/internal/bridge"
	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/composer"
	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/correlation"
	"github.com/harshkushwah5/LVHub/internal/decisions"
	"github.com/harshkushwah5/LVHub/internal/entry"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/exit"
	"github.com/harshkushwah5/LVHub/internal/gate"
	"github.com/harshkushwah5/LVHub/internal/learning"
	"github.com/harshkushwah5/LVHub/internal/logging"
	"github.com/harshkushwah5/LVHub/internal/manager"
	"github.com/harshkushwah5/LVHub/internal/ops"
	"github.com/harshkushwah5/LVHub/internal/paper"
	"github.com/harshkushwah5/LVHub/internal/realtime"
	"github.com/harshkushwah5/LVHub/internal/reports"
	"github.com/harshkushwah5/LVHub/internal/risk"
	"github.com/harshkushwah5/LVHub/internal/riskfreeze"
	"github.com/harshkushwah5/LVHub/internal/scorecard"
	"github.com/harshkushwah5/LVHub/internal/session"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/harshkushwah5/LVHub/internal/timeframe"
)

func main() {
	zerolog.TimeFieldFormat = time.RFC3339
	redactor := logging.NewSecretRedactor()
	log.Logger = log.Output(logging.NewRedactingWriter(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: "15:04:05"}, redactor)).Hook(redactor)

	const usage = "Usage: lvhub <serve|run|migrate|backfill|scorecard [--days N]|freeze-risk --reason TEXT [--allow-looser-risk]|export-options --symbol S --from D --to D --out F|decisions-status [--json]>"
	if len(os.Args) < 2 {
		fmt.Println(usage)
		os.Exit(1)
	}

	subcmd := os.Args[1]
	scorecardDays := 30
	freezeReason := ""
	var exportSymbol, exportFrom, exportTo, exportOut string
	decisionsJSON := false
	allowLooser := false
	switch subcmd {
	case "serve", "run", "migrate", "backfill":
		if subcmd != "backfill" {
			fs := flag.NewFlagSet(subcmd, flag.ExitOnError)
			_ = fs.Parse(os.Args[2:])
		}
	case "scorecard":
		fs := flag.NewFlagSet(subcmd, flag.ExitOnError)
		fs.IntVar(&scorecardDays, "days", 30, "days of predictions to score")
		_ = fs.Parse(os.Args[2:])
	case "decisions-status":
		fs := flag.NewFlagSet(subcmd, flag.ExitOnError)
		fs.BoolVar(&decisionsJSON, "json", false, "print JSON")
		_ = fs.Parse(os.Args[2:])
	case "export-options":
		fs := flag.NewFlagSet(subcmd, flag.ExitOnError)
		fs.StringVar(&exportSymbol, "symbol", "NIFTY", "NIFTY or BANKNIFTY")
		fs.StringVar(&exportFrom, "from", "", "first IST date, YYYY-MM-DD")
		fs.StringVar(&exportTo, "to", "", "last IST date, YYYY-MM-DD (inclusive)")
		fs.StringVar(&exportOut, "out", "", "CSV file to write")
		_ = fs.Parse(os.Args[2:])
		if exportFrom == "" || exportTo == "" || exportOut == "" {
			fmt.Println("export-options needs --from, --to and --out")
			os.Exit(1)
		}
	case "freeze-risk":
		fs := flag.NewFlagSet(subcmd, flag.ExitOnError)
		fs.StringVar(&freezeReason, "reason", "", "why the risk limits are being frozen (required)")
		fs.BoolVar(&allowLooser, "allow-looser-risk", false, "accept a limit higher than the current freeze")
		_ = fs.Parse(os.Args[2:])
	default:
		fmt.Println(usage)
		os.Exit(1)
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatal().Err(err).Msg("failed loading config")
	}
	effectiveRisk := riskfreeze.Limits{
		MaxCapital: cfg.Risk.MaxCapital, MaxPerPosition: cfg.Risk.MaxPerPosition, MaxPositions: cfg.Risk.MaxPositions,
		MaxRiskPerTrade: cfg.Risk.MaxRiskPerTrade, DailyLossLimit: cfg.Risk.DailyLossLimit,
		MaxConcurrentPositions: cfg.MaxConcurrentPositions,
	}
	if subcmd == "freeze-risk" {
		ch, err := riskfreeze.Freeze(riskfreeze.DefaultFrozenPath, riskfreeze.DefaultLogPath, effectiveRisk, cfg.ConsensusMode, freezeReason, ops.Build(), allowLooser, time.Now())
		if err != nil {
			fmt.Println("freeze-risk refused:", err)
			os.Exit(1)
		}
		fmt.Printf("Risk limits frozen at %s (%s): %+v, consensus mode %s\n", ch.At, ch.Reason, ch.New, ch.NewMode)
		return
	}
	if err := cfg.ValidateSecrets(); err != nil {
		log.Fatal().Err(err).Msg("secret validation failed")
	}
	if subcmd == "serve" || subcmd == "run" {
		if cfg.ConsensusMode != "" && cfg.ConsensusMode != manager.ConsensusModeEqual && cfg.ConsensusMode != manager.ConsensusModeScored {
			log.Fatal().Str("consensus_mode", cfg.ConsensusMode).Msg("consensus.mode must be equal or scored")
		}
		checkFrozenRisk(cfg.TelegramBotToken, cfg.TelegramChatID, effectiveRisk, cfg.ConsensusMode)
	}

	dbSSL := strings.Contains(cfg.DatabaseURL, "sslmode=require") || strings.Contains(cfg.DatabaseURL, "sslmode=verify-full")
	log.Info().
		Bool("cf_access_configured", cfg.CFAccessTeamDomain != "" && cfg.CFAccessAud != "").
		Int("admin_emails", len(cfg.AdminEmails)).
		Bool("service_api_key_set", cfg.ServiceAPIKey != "").
		Bool("db_ssl", dbSSL).
		Int("telegram_allowed_chats", len(cfg.TelegramAllowedChatIDs)).
		Int("telegram_admin_chats", len(cfg.TelegramAdminChatIDs)).
		Str("env", cfg.AppEnv).
		Msg("security configuration summary")

	if strings.EqualFold(cfg.AppEnv, "production") {
		if cfg.CFAccessTeamDomain == "" || cfg.CFAccessAud == "" {
			log.Fatal().Msg("production requires CF_ACCESS_TEAM_DOMAIN and CF_ACCESS_AUD")
		}
		if len(cfg.AdminEmails) == 0 {
			log.Fatal().Msg("production requires at least one LVHUB_ADMIN_EMAILS")
		}
		if !dbSSL {
			log.Fatal().Msg("production requires DATABASE_URL with sslmode=require")
		}
		if len(cfg.TelegramAdminChatIDs) == 0 {
			log.Fatal().Msg("production requires TELEGRAM_ADMIN_CHAT_IDS")
		}
	}
	if err := storage.CheckDatabaseSSL(cfg.DatabaseURL, cfg.AppEnv, log.Logger); err != nil {
		log.Fatal().Err(err).Msg("database SSL check failed")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// decisions-status only reads: it does not migrate.
	if subcmd != "decisions-status" {
		if err := storage.RunMigrations(cfg.DatabaseURL, ""); err != nil {
			log.Fatal().Err(err).Msg("database migration failed")
		}
	}

	store, err := storage.NewPostgresStore(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatal().Err(err).Msg("failed connecting to PostgreSQL")
	}
	defer store.Close()

	if subcmd == "migrate" {
		log.Info().Msg("PostgreSQL migrations completed")
		return
	}
	if subcmd == "decisions-status" {
		// Prints and exits: no server, no agents, no price feed, nothing written.
		if _, err := decisions.Run(ctx, store, decisions.DefaultApprovalsPath, os.Stdout, decisionsJSON, time.Now()); err != nil {
			log.Fatal().Err(err).Msg("decisions-status failed")
		}
		return
	}
	if subcmd == "export-options" {
		// Writes the CSV and exits: no server, no agents.
		from, err1 := time.ParseInLocation("2006-01-02", exportFrom, ops.IST())
		to, err2 := time.ParseInLocation("2006-01-02", exportTo, ops.IST())
		if err1 != nil || err2 != nil || to.Before(from) {
			log.Fatal().Msg("export-options: --from and --to must be YYYY-MM-DD dates with from <= to")
		}
		f, err := os.Create(exportOut)
		if err != nil {
			log.Fatal().Err(err).Msg("export-options: cannot create output file")
		}
		n, err := reports.ExportOptionsSnapshots(ctx, store, strings.ToUpper(exportSymbol), from, to.Add(24*time.Hour-time.Nanosecond), f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			log.Fatal().Err(err).Msg("export-options failed")
		}
		fmt.Printf("Wrote %d option rows for %s, %s to %s, to %s\n", n, strings.ToUpper(exportSymbol), exportFrom, exportTo, exportOut)
		return
	}
	if subcmd == "scorecard" {
		// Prints the table and exits: no server, no agents.
		lines, err := scorecard.Load(ctx, store, scorecardDays, time.Now())
		if err != nil {
			log.Fatal().Err(err).Msg("scorecard query failed")
		}
		fmt.Print(scorecard.FormatTable(lines, scorecardDays))
		return
	}

	angelClient := clients.NewAngelClient(cfg.AngelAPIKey, cfg.AngelClientCode, cfg.AngelMPIN, cfg.AngelTOTPSecret, cfg.AngelBaseURL, nil)
	if subcmd == "backfill" {
		fs := flag.NewFlagSet("backfill", flag.ExitOnError)
		jobType := fs.String("type", "all", "candles|bhavcopy|vix|sector|iv-compute|all|lvtrade-import")
		symbol := fs.String("symbol", "NIFTY", "symbol")
		timeframeStr := fs.String("tf", "ONE_DAY", "ONE_MINUTE|FIVE_MINUTE|FIFTEEN_MINUTE|ONE_DAY")
		fromStr := fs.String("from", "", "YYYY-MM-DD")
		toStr := fs.String("to", "", "YYYY-MM-DD")
		lvPath := fs.String("lvtrade-path", cfg.LVTradeDataPath, "Absolute path to LVTrade data folder")
		_ = fs.Parse(os.Args[2:])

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
				_, _ = sched.EnqueueJob(ctx, "candles", "NIFTY", "ONE_DAY", from, to)
				_, _ = sched.EnqueueJob(ctx, "candles", "NIFTY", "FIFTEEN_MINUTE", from, to)
				_, _ = sched.EnqueueJob(ctx, "candles", "NIFTY", "FIVE_MINUTE", from, to)
				_, _ = sched.EnqueueJob(ctx, "candles", "BANKNIFTY", "ONE_DAY", from, to)
				_, _ = sched.EnqueueJob(ctx, "candles", "BANKNIFTY", "FIFTEEN_MINUTE", from, to)
				_, _ = sched.EnqueueJob(ctx, "candles", "BANKNIFTY", "FIVE_MINUTE", from, to)
				_, _ = sched.EnqueueJob(ctx, "vix", "INDIAVIX", "ONE_DAY", from, to)
				_, _ = sched.EnqueueJob(ctx, "sector", "", "ONE_DAY", from, to)
				_, _ = sched.EnqueueJob(ctx, "bhavcopy", "", "DAILY_EOD", from, to)
			} else if *jobType != "" {
				_, _ = sched.EnqueueJob(ctx, *jobType, *symbol, *timeframeStr, from, to)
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
		return
	}
	tavilyClient := clients.NewTavilyClient(cfg.TavilyAPIKey, cfg.TavilyBaseURL, nil)
	openaiClient := clients.NewOpenAIClient(cfg.OpenAIAPIKey, cfg.OpenAIModel, cfg.OpenAIBaseURL, nil)
	tgClient := clients.NewTelegramClient(cfg.TelegramBotToken, "", nil)

	optionsAgent := agents.NewOptionsChainAgent(angelClient, store, nil)
	// Strike selection must fit the same per-trade limits the release gate enforces.
	optionsAgent.SetRiskBudget(cfg.Risk.MaxRiskPerTrade, cfg.Risk.MaxPerPosition)
	agentList := []agents.Agent{
		agents.NewMarketTrendAgent(angelClient, store),
		agents.NewNewsSentimentAgent(tavilyClient, openaiClient, store),
		agents.NewStrategyTesterAgent(angelClient, store, cfg.Strategies, "NIFTY"),
		optionsAgent,
	}

	auditLogger := audit.NewLogger(store.Pool, log.Logger)
	relGate := gate.NewReleaseGate(cfg.Risk, true)
	lvBridge := bridge.NewLVTradeBridge(cfg.LVTradeBaseURL, nil, store)
	lvBridge.Configure(cfg.LVTradeCallbackURL, cfg.LVTradeBridgeEnabled, cfg.LVTradeBridgeDryRun, log.Logger)
	lvBridge.AttachAudit(auditLogger)
	lvBridge.SetAPIKey(cfg.ServiceAPIKey)
	if cfg.LVTradeBridgeCapped != "" {
		log.Warn().Msg(cfg.LVTradeBridgeCapped)
	}
	if cfg.LVTradeBridgeEnabled && !cfg.LVTradeBridgeDryRun {
		log.Warn().Msg("LVTrade bridge is ENABLED with DRY_RUN=false — real signals will be sent to LVTrade")
	} else if cfg.LVTradeBridgeEnabled && cfg.LVTradeBridgeDryRun {
		log.Info().Msg("LVTrade bridge enabled in DRY_RUN mode — signals logged, not sent")
	} else {
		log.Info().Msg("LVTrade bridge disabled — paper-only mode")
	}
	clients.SetLotSizeMaster(optionsAgent.NFOMaster())
	mgr := manager.NewResearchManager(agentList, store, relGate, lvBridge, tgClient, cfg.TelegramChatID)
	intervals := map[string]time.Duration{}
	for name, mins := range cfg.AgentMinIntervalMinutes {
		intervals[name] = time.Duration(mins) * time.Minute
	}
	mgr.SetAgentIntervals(intervals)

	bus := eventbus.New(log.Logger)
	pgBus := eventbus.NewPGBus(store.Pool, log.Logger)
	riskMgr := risk.NewManagerV2(store, bus, cfg.Risk, log.Logger)
	riskMgr.AttachAudit(auditLogger)
	smartEntry := entry.New(angelClient, store, bus, log.Logger)
	mgr.AttachWeek3(bus, riskMgr, smartEntry)
	mgr.SetLVTradeBridgeEnabled(cfg.LVTradeBridgeEnabled)

	monitor := ops.NewMonitor(tgClient, cfg.TelegramChatID, ops.StaticInfo{
		BridgeEnabled: cfg.LVTradeBridgeEnabled,
		BridgeDryRun:  cfg.LVTradeBridgeDryRun,
		ConsensusMode: cfg.ConsensusMode,
		RiskLimitsText: ops.RiskLimitsText(cfg.Risk.MaxCapital, cfg.Risk.MaxPerPosition, cfg.Risk.MaxPositions,
			cfg.Risk.MaxRiskPerTrade, cfg.Risk.DailyLossLimit, cfg.MaxConcurrentPositions),
	}, nil)
	mgr.SetAgentObserver(monitor.AgentRun)
	monitor.SetRecorder(store)
	lvBridge.SetModeObserver(monitor.BridgeMode)
	mgr.SetConsensus(cfg.ConsensusMode, store)
	ledger := scorecard.NewLedger(store)
	mgr.AttachLedger(ledger)

	if subcmd == "run" {
		res, runErr := mgr.RunCycle(ctx)
		if runErr != nil {
			log.Fatal().Err(runErr).Msg("research cycle failed")
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return
	}

	// serve: start realtime feeds, smart exit, reports scheduler, telegram bot, and Fiber API on :8080
	symbols := []realtime.SymbolSpec{
		{Exchange: "NSE", Symbol: "Nifty 50", Token: clients.AngelSymbolTokens["NIFTY"]},
		{Exchange: "NSE", Symbol: "Nifty Bank", Token: clients.AngelSymbolTokens["BANKNIFTY"]},
	}
	priceFeed := realtime.NewPriceFeed(angelClient, bus, pgBus, store, symbols, 15*time.Second, log.Logger)
	priceFeed.SetMarketHoursOnly(true)
	oiMon := realtime.NewOIMonitor(angelClient, bus, store, []string{"NIFTY", "BANKNIFTY"}, 0.15, 5*time.Minute, log.Logger)
	smartExit := exit.New(angelClient, store, bus, log.Logger)
	vixAn := correlation.NewVIXAnalyzer(bus)
	mtfAnalyzer := timeframe.NewMTFAnalyzer(angelClient, store, log.Logger)
	corrEngine := correlation.NewCorrelationEngine(angelClient, store, bus, log.Logger)
	profiler := session.NewSessionProfiler(store, log.Logger)
	patternTracker := learning.NewPatternTracker(store, log.Logger)
	paramTuner := learning.NewParamTuner(store, log.Logger)
	abTester := learning.NewABTester(store, paramTuner, log.Logger)
	selfOpt := learning.NewSelfOptimizer(patternTracker, paramTuner, abTester, tgClient, cfg.TelegramChatID, store, log.Logger)
	dailyRpt := reports.NewDailyGenerator(store, tgClient, cfg.TelegramChatID, log.Logger)
	dailyRpt.SetExtraLines(func(c context.Context) []string {
		var out []string
		if lines, err := scorecard.Load(c, store, 30, time.Now()); err != nil {
			log.Warn().Err(err).Msg("scorecard for the daily message failed")
		} else {
			out = scorecard.DailyLines(lines)
		}
		dctx, cancel := context.WithTimeout(c, 20*time.Second)
		defer cancel()
		rows := decisions.Evaluate(decisions.Gather(dctx, store, decisions.DefaultApprovalsPath, time.Now()), time.Now())
		return append(out, decisions.DailyLine(rows))
	})
	weeklyRpt := reports.NewWeeklyGenerator(store, tgClient, cfg.TelegramChatID, log.Logger)

	mgr.AttachMTF(mtfAnalyzer)

	var paperTrader *paper.Trader
	if cfg.PaperTradingEnabled {
		paperTrader = paper.New(store, bus, smartExit, riskMgr, log.Logger)
		paperTrader.Configure(cfg.TargetRiskMultiple, cfg.MaxConcurrentPositions)
		paperTrader.SetLimits(paper.Limits{
			MaxPerPosition:  cfg.Risk.MaxPerPosition,
			MaxRiskPerTrade: cfg.Risk.MaxRiskPerTrade,
			MaxConsensus:    cfg.Risk.MaxPositions,
			MaxComposer:     cfg.MaxConcurrentPositions,
		})
		if err := paperTrader.LoadOpenPositions(ctx); err != nil {
			log.Warn().Err(err).Msg("could not load open paper positions")
		}
		mgr.AttachPaperTrader(paperTrader)
		paperSub := paper.NewSubscriber(paperTrader, bus, log.Logger)
		go paperSub.Start(ctx)
	}

	var comp *composer.Composer
	var promoter *composer.Promoter
	var autoSched *composer.AutoScheduler
	var autoPromoter *composer.AutoPromoter
	var attrEngine *composer.AttributionEngine
	var overfitDet *composer.OverfitDetector
	var rollbackMon *composer.RollbackMonitor
	var costGuard *composer.CostGuard
	if cfg.Composer.Enabled {
		comp = composer.New(store, log.Logger)
		comp.SetMaxActive(cfg.Composer.MaxActiveStrategies)
		sb := composer.NewStateBuilder(store)
		promoter = composer.NewPromoter(comp, store, log.Logger)
		promoter.AttachAudit(auditLogger)
		promoter.Configure(
			cfg.Composer.MinPaperTradesBeforePromotion,
			cfg.Composer.MaxActiveStrategies,
			cfg.Composer.MinEdgePctVsBaseline/100.0,
			cfg.Composer.PValueThreshold,
		)
		sim := composer.NewSimilarityChecker(store, cfg.ComposerAutomation.SimilarityThreshold)
		genetic := composer.NewGeneticEngine(comp, store, sim, log.Logger)
		genetic.Configure(
			cfg.ComposerAutomation.MaxChildrenPerWeek,
			cfg.ComposerAutomation.MaxChildrenPerParentPerWeek,
			cfg.ComposerAutomation.CrossoverProbability,
		)
		autoSched = composer.NewAutoScheduler(genetic, comp, promoter, store, store, log.Logger)
		autoPromoter = composer.NewAutoPromoter(store, tgClient, cfg.TelegramChatID, store, auditLogger, log.Logger)
		attrEngine = composer.NewAttributionEngine(store, log.Logger)
		overfitDet = composer.NewOverfitDetector(store, cfg.ComposerAutomation.DivergenceThresholdPct/100.0, cfg.ComposerAutomation.MinTradesForOverfitCheck, log.Logger)
		rollbackMon = composer.NewRollbackMonitor(store, tgClient, cfg.TelegramChatID, cfg.ComposerAutomation.MaxConsecutiveLosses, log.Logger)
		costGuard = composer.NewCostGuard(cfg.ComposerAutomation.MaxCycleMs, cfg.ComposerAutomation.ThrottleDurationHours, log.Logger)

		mgr.AttachComposer(comp, sb)
		mgr.AttachCostGuard(costGuard)

		log.Info().Bool("composer_automation", true).Bool("auto_promote_default", false).Msg("composer automation initialized")

		go func() {
			ch := bus.Subscribe(eventbus.EventTradeClosed, 100)
			defer bus.Unsubscribe(eventbus.EventTradeClosed, ch)
			for {
				select {
				case <-ctx.Done():
					return
				case evt, ok := <-ch:
					if !ok {
						return
					}
					sid, _ := evt.Payload["strategy_id"].(int)
					pnl, _ := evt.Payload["pnl"].(float64)
					if sid > 0 {
						rollbackMon.OnTradeClosed(ctx, sid, pnl)
					}
				}
			}
		}()
	}

	go priceFeed.Start(ctx)
	go oiMon.Start(ctx)
	go smartExit.StartTickListener(ctx, bus)
	monitor.Startup()
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				monitor.Check()
			}
		}
	}()
	go func() {
		runIfMarketHours := func() {
			if !isNSEMarketHours(time.Now()) {
				return
			}
			_, rErr := mgr.RunCycle(ctx)
			if rErr != nil {
				log.Warn().Err(rErr).Msg("scheduled research cycle failed")
			}
			monitor.CycleCompleted(rErr)
		}
		runIfMarketHours()
		rcTicker := time.NewTicker(5 * time.Minute)
		defer rcTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-rcTicker.C:
				runIfMarketHours()
			}
		}
	}()
	go func() {
		mtfTicker := time.NewTicker(5 * time.Minute)
		defer mtfTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-mtfTicker.C:
				if !isNSEMarketHours(time.Now()) {
					continue
				}
				_, _ = mtfAnalyzer.Analyze(ctx, "NIFTY", clients.AngelSymbolTokens["NIFTY"])
				_, _ = mtfAnalyzer.Analyze(ctx, "BANKNIFTY", clients.AngelSymbolTokens["BANKNIFTY"])
			}
		}
	}()
	go func() {
		ist := istLocation()
		t := time.NewTicker(1 * time.Minute)
		defer t.Stop()
		var lastScore, lastDaily, lastSession, lastCorr, lastWeekly, lastPromoter, lastAttr, lastAutoGen, lastAutoProm, lastWeeklyGen, lastOverfit string
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				loc := now.In(ist)
				dayKey := loc.Format("2006-01-02")
				isWeekday := loc.Weekday() >= time.Monday && loc.Weekday() <= time.Friday
				if isWeekday && loc.Hour() == 15 && loc.Minute() == 35 && lastScore != dayKey {
					lastScore = dayKey
					n := ledger.ScoreMatured(ctx, now)
					log.Info().Int("scored", n).Msg("scorecard: day's predictions scored")
				}
				if isWeekday && loc.Hour() == 15 && loc.Minute() == 45 && lastDaily != dayKey {
					lastDaily = dayKey
					_, _ = dailyRpt.Generate(ctx, loc)
					_ = selfOpt.RunDailyCycle(ctx)
				}
				if isWeekday && loc.Hour() == 15 && loc.Minute() == 50 && lastSession != dayKey {
					lastSession = dayKey
					_ = profiler.AggregateToday(ctx)
				}
				if isWeekday && loc.Hour() == 16 && loc.Minute() == 0 && lastCorr != dayKey {
					lastCorr = dayKey
					_, _ = corrEngine.ComputeDaily(ctx)
				}
				if loc.Weekday() == time.Friday && loc.Hour() == 16 && loc.Minute() == 0 && lastWeekly != dayKey {
					lastWeekly = dayKey
					_, _ = weeklyRpt.Generate(ctx)
				}
				if isWeekday && loc.Hour() == 16 && loc.Minute() == 5 && lastPromoter != dayKey {
					lastPromoter = dayKey
					if promoter != nil {
						_ = promoter.Review(ctx)
					}
				}
				if isWeekday && loc.Hour() == 15 && loc.Minute() == 55 && lastAttr != dayKey {
					lastAttr = dayKey
					if attrEngine != nil {
						_ = attrEngine.RunDaily(ctx, loc)
					}
				}
				if isWeekday && loc.Hour() == 16 && loc.Minute() == 10 && lastAutoGen != dayKey {
					lastAutoGen = dayKey
					if autoSched != nil {
						_ = autoSched.DailyRun(ctx)
					}
				}
				if isWeekday && loc.Hour() == 16 && loc.Minute() == 15 && lastAutoProm != dayKey {
					lastAutoProm = dayKey
					if autoPromoter != nil {
						_ = autoPromoter.Review(ctx)
					}
				}
				if loc.Weekday() == time.Sunday && loc.Hour() == 17 && loc.Minute() == 0 && lastWeeklyGen != dayKey {
					lastWeeklyGen = dayKey
					if autoSched != nil {
						_ = autoSched.WeeklyRun(ctx)
					}
				}
				if loc.Weekday() == time.Sunday && loc.Hour() == 17 && loc.Minute() == 30 && lastOverfit != dayKey {
					lastOverfit = dayKey
					if overfitDet != nil {
						_ = overfitDet.Scan(ctx)
					}
				}
			}
		}
	}()

	tgBot := bot.NewBot(tgClient, store, cfg.TelegramChatID)
	tgBot.SetAllowedChats(cfg.TelegramAllowedChatIDs, cfg.TelegramAdminChatIDs)
	tgBot.AttachAudit(auditLogger)
	tgBot.AttachPaper(paperTrader)
	tgBot.AttachComposer(comp, promoter)
	tgBot.AttachComposerAuto(autoPromoter)
	tgBot.AttachAngel(angelClient)
	tgBot.AttachBridge(lvBridge)
	go tgBot.Start(ctx)

	var cfAccess *api.CFAccess
	if cfg.CFAccessTeamDomain != "" && cfg.CFAccessAud != "" {
		cfAccess, err = api.NewCFAccess(ctx, cfg.CFAccessTeamDomain, cfg.CFAccessAud)
		if err != nil {
			log.Fatal().Err(err).Msg("cloudflare access init failed")
		}
	}

	h := api.NewHandlers(store)
	h.AttachHealth(monitor.Health)
	h.AttachScorecard(func(c context.Context, days int) (any, error) {
		return scorecard.Load(c, store, days, time.Now())
	})
	h.AttachWeek3(bus, riskMgr, vixAn)
	h.AttachSecurity(cfg.ServiceAPIKey, cfg.AdminEmails, cfAccess, auditLogger)
	h.AttachPaper(paperTrader)
	h.AttachComposer(comp, promoter)
	h.AttachComposerAuto(costGuard, cfg.ComposerAutomation.MaxChildrenPerWeek)
	h.AttachAngel(angelClient)
	h.AttachBridge(lvBridge, bus)
	srv := api.NewServer(store, h)
	go func() {
		<-ctx.Done()
		log.Info().Msg("shutting down gracefully...")
		bus.Close()
		_ = srv.Shutdown()
	}()

	if err := api.Listen(srv, cfg.ServerPort); err != nil {
		log.Error().Err(err).Msg("API server stopped")
	}
}

func istLocation() *time.Location { return ops.IST() }

func isNSEMarketHours(now time.Time) bool { return ops.MarketOpen(now) }

// checkFrozenRisk compares the effective risk limits with config/frozen_risk.json. A looser limit
// refuses to start, with a Telegram alert and the command to run; any other difference starts with
// a warning and one Telegram message.
func checkFrozenRisk(token, chatID string, effective riskfreeze.Limits, mode string) {
	notify := func(text string) {
		if token == "" || chatID == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = clients.NewTelegramClient(token, "", nil).SendMessage(ctx, chatID, text)
	}
	v, err := riskfreeze.Check(riskfreeze.DefaultFrozenPath, effective, mode)
	if errors.Is(err, riskfreeze.ErrNotFrozen) {
		log.Warn().Str("command", riskfreeze.Command).Msg("risk limits are not frozen; run freeze-risk")
		return
	}
	if err != nil {
		log.Fatal().Err(err).Msg("reading frozen risk limits failed")
	}
	if v.Refuse() {
		why := fmt.Sprintf("risk limits looser than frozen (%v)", v.Looser)
		if v.ModeChanged {
			why = fmt.Sprintf("consensus.mode %q is not the frozen %q", mode, v.Frozen.ConsensusMode)
		}
		msg := fmt.Sprintf("LVHub refused to start: %s. If this is intended, run: %s", why, riskfreeze.Command)
		notify(msg)
		fmt.Println(msg)
		log.Fatal().Interface("looser", v.Looser).Msg("risk limits looser than frozen")
	}
	if len(v.Other) > 0 {
		log.Warn().Interface("differences", v.Other).Msg("risk limits differ from the frozen copy (tighter)")
		notify(fmt.Sprintf("LVHub started with risk limits tighter than frozen: %v. Freeze them with freeze-risk if this is intended.", v.Other))
	}
}
