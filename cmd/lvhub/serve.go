package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/api"
	"github.com/harshkushwah5/LVHub/internal/audit"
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
	"github.com/rs/zerolog/log"
)

// serve starts the agents, the research loop, the bots and the HTTP API. With subcmd "run" it
// runs one research cycle and returns instead.
func serve(ctx context.Context, cfg *config.Config, store *storage.Store, angelClient *clients.AngelClient, subcmd string) {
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
	riskMgr := risk.NewManager(store, bus, cfg.Risk, log.Logger)
	riskMgr.AttachAudit(auditLogger)
	smartEntry := entry.New(angelClient, store, bus, log.Logger)
	mgr.AttachBusRiskAndEntry(bus, riskMgr, smartEntry)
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
	mgr.AttachShadowRecorder(store, cfg.LVTradeCalendarPath)

	if subcmd == "run" {
		res, runErr := mgr.RunCycle(ctx)
		if runErr != nil {
			log.Fatal().Err(runErr).Msg("research cycle failed")
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			log.Error().Err(err).Msg("writing the cycle result failed")
		}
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
	dailyRpt.SetPaidAPICounts(func(date time.Time) (int, int) {
		return tavilyClient.CallsOn(date), openaiClient.CallsOn(date)
	})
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
				if _, err := mtfAnalyzer.Analyze(ctx, "NIFTY", clients.AngelSymbolTokens["NIFTY"]); err != nil {
					log.Warn().Err(err).Msg("multi-timeframe analysis failed")
				}
				if _, err := mtfAnalyzer.Analyze(ctx, "BANKNIFTY", clients.AngelSymbolTokens["BANKNIFTY"]); err != nil {
					log.Warn().Err(err).Msg("multi-timeframe analysis failed")
				}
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
					if _, err := dailyRpt.Generate(ctx, loc); err != nil {
						log.Warn().Err(err).Msg("daily report failed")
					}
					if err := selfOpt.RunDailyCycle(ctx); err != nil {
						log.Warn().Err(err).Msg("learning daily cycle failed")
					}
				}
				if isWeekday && loc.Hour() == 15 && loc.Minute() == 50 && lastSession != dayKey {
					lastSession = dayKey
					if err := profiler.AggregateToday(ctx); err != nil {
						log.Warn().Err(err).Msg("session profile aggregation failed")
					}
				}
				if isWeekday && loc.Hour() == 16 && loc.Minute() == 0 && lastCorr != dayKey {
					lastCorr = dayKey
					if _, err := corrEngine.ComputeDaily(ctx); err != nil {
						log.Warn().Err(err).Msg("daily correlation failed")
					}
				}
				if loc.Weekday() == time.Friday && loc.Hour() == 16 && loc.Minute() == 0 && lastWeekly != dayKey {
					lastWeekly = dayKey
					if _, err := weeklyRpt.Generate(ctx); err != nil {
						log.Warn().Err(err).Msg("weekly report failed")
					}
				}
				if isWeekday && loc.Hour() == 16 && loc.Minute() == 5 && lastPromoter != dayKey {
					lastPromoter = dayKey
					if promoter != nil {
						if err := promoter.Review(ctx); err != nil {
							log.Warn().Err(err).Msg("composer promotion review failed")
						}
					}
				}
				if isWeekday && loc.Hour() == 15 && loc.Minute() == 55 && lastAttr != dayKey {
					lastAttr = dayKey
					if attrEngine != nil {
						if err := attrEngine.RunDaily(ctx, loc); err != nil {
							log.Warn().Err(err).Msg("strategy attribution failed")
						}
					}
				}
				if isWeekday && loc.Hour() == 16 && loc.Minute() == 10 && lastAutoGen != dayKey {
					lastAutoGen = dayKey
					if autoSched != nil {
						if err := autoSched.DailyRun(ctx); err != nil {
							log.Warn().Err(err).Msg("composer daily generation failed")
						}
					}
				}
				if isWeekday && loc.Hour() == 16 && loc.Minute() == 15 && lastAutoProm != dayKey {
					lastAutoProm = dayKey
					if autoPromoter != nil {
						if err := autoPromoter.Review(ctx); err != nil {
							log.Warn().Err(err).Msg("composer auto-promotion review failed")
						}
					}
				}
				if loc.Weekday() == time.Sunday && loc.Hour() == 17 && loc.Minute() == 0 && lastWeeklyGen != dayKey {
					lastWeeklyGen = dayKey
					if autoSched != nil {
						if err := autoSched.WeeklyRun(ctx); err != nil {
							log.Warn().Err(err).Msg("composer weekly generation failed")
						}
					}
				}
				if loc.Weekday() == time.Sunday && loc.Hour() == 17 && loc.Minute() == 30 && lastOverfit != dayKey {
					lastOverfit = dayKey
					if overfitDet != nil {
						if err := overfitDet.Scan(ctx); err != nil {
							log.Warn().Err(err).Msg("overfitting scan failed")
						}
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
		var err error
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
	h.AttachBusRiskAndVIX(bus, riskMgr, vixAn)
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
		if err := srv.Shutdown(); err != nil {
			log.Warn().Err(err).Msg("http server shutdown failed")
		}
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
		if err := clients.NewTelegramClient(token, "", nil).SendMessage(ctx, chatID, text); err != nil {
			log.Warn().Err(err).Msg("frozen-risk telegram alert failed")
		}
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
