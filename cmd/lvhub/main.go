package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/api"
	"github.com/harshkushwah5/LVHub/internal/bot"
	"github.com/harshkushwah5/LVHub/internal/bridge"
	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/correlation"
	"github.com/harshkushwah5/LVHub/internal/entry"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/exit"
	"github.com/harshkushwah5/LVHub/internal/gate"
	"github.com/harshkushwah5/LVHub/internal/manager"
	"github.com/harshkushwah5/LVHub/internal/realtime"
	"github.com/harshkushwah5/LVHub/internal/reports"
	"github.com/harshkushwah5/LVHub/internal/risk"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

func main() {
	zerolog.TimeFieldFormat = time.RFC3339
	log.Logger = log.Output(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: "15:04:05"})

	if len(os.Args) < 2 {
		fmt.Println("Usage: lvhub <serve|run|migrate>")
		os.Exit(1)
	}

	subcmd := os.Args[1]
	switch subcmd {
	case "serve", "run", "migrate":
		fs := flag.NewFlagSet(subcmd, flag.ExitOnError)
		_ = fs.Parse(os.Args[2:])
	default:
		fmt.Println("Usage: lvhub <serve|run|migrate>")
		os.Exit(1)
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatal().Err(err).Msg("failed loading config")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := storage.RunMigrations(cfg.DatabaseURL, ""); err != nil {
		log.Fatal().Err(err).Msg("database migration failed")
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

	angelClient := clients.NewAngelClient(cfg.AngelAPIKey, cfg.AngelClientCode, cfg.AngelMPIN, cfg.AngelTOTPSecret, cfg.AngelBaseURL, nil)
	tavilyClient := clients.NewTavilyClient(cfg.TavilyAPIKey, cfg.TavilyBaseURL, nil)
	openaiClient := clients.NewOpenAIClient(cfg.OpenAIAPIKey, cfg.OpenAIModel, cfg.OpenAIBaseURL, nil)
	tgClient := clients.NewTelegramClient(cfg.TelegramBotToken, "", nil)

	agentList := []agents.Agent{
		agents.NewMarketTrendAgent(angelClient, store),
		agents.NewNewsSentimentAgent(tavilyClient, openaiClient, store),
		agents.NewStrategyTesterAgent(angelClient, store, cfg.Strategies, "NIFTY"),
		agents.NewOptionsChainAgent(angelClient, store, nil),
	}

	relGate := gate.NewReleaseGate(cfg.Risk, true)
	lvBridge := bridge.NewLVTradeBridge(cfg.LVTradeBaseURL, nil, store)
	mgr := manager.NewResearchManager(agentList, store, relGate, lvBridge, tgClient, cfg.TelegramChatID)

	bus := eventbus.New(log.Logger)
	pgBus := eventbus.NewPGBus(store.Pool, log.Logger)
	riskMgr := risk.NewManagerV2(store, bus, cfg.Risk, log.Logger)
	smartEntry := entry.New(angelClient, store, bus, log.Logger)
	mgr.AttachWeek3(bus, riskMgr, smartEntry)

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
	priceFeed := realtime.NewPriceFeed(angelClient, bus, pgBus, store, symbols, time.Second, log.Logger)
	oiMon := realtime.NewOIMonitor(angelClient, bus, store, []string{"NIFTY", "BANKNIFTY"}, 0.15, 5*time.Minute, log.Logger)
	smartExit := exit.New(angelClient, store, bus, log.Logger)
	vixAn := correlation.NewVIXAnalyzer(bus)
	dailyRpt := reports.NewDailyGenerator(store, tgClient, cfg.TelegramChatID, log.Logger)
	weeklyRpt := reports.NewWeeklyGenerator(store, tgClient, cfg.TelegramChatID, log.Logger)

	go priceFeed.Start(ctx)
	go oiMon.Start(ctx)
	go smartExit.StartTickListener(ctx, bus)
	go func() {
		ist, _ := time.LoadLocation("Asia/Kolkata")
		t := time.NewTicker(1 * time.Minute)
		defer t.Stop()
		var lastDaily, lastWeekly string
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				loc := now.In(ist)
				dayKey := loc.Format("2006-01-02")
				if loc.Weekday() >= time.Monday && loc.Weekday() <= time.Friday && loc.Hour() == 15 && loc.Minute() == 45 && lastDaily != dayKey {
					lastDaily = dayKey
					_, _ = dailyRpt.Generate(ctx, loc)
				}
				if loc.Weekday() == time.Friday && loc.Hour() == 16 && loc.Minute() == 0 && lastWeekly != dayKey {
					lastWeekly = dayKey
					_, _ = weeklyRpt.Generate(ctx)
				}
			}
		}
	}()

	tgBot := bot.NewBot(tgClient, store, cfg.TelegramChatID)
	go tgBot.Start(ctx)

	h := api.NewHandlers(store)
	h.AttachWeek3(bus, riskMgr, vixAn)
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
