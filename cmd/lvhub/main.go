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
	"github.com/harshkushwah5/LVHub/internal/gate"
	"github.com/harshkushwah5/LVHub/internal/manager"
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

	// serve: start Fiber API on :8080 + Telegram bot long-polling + graceful shutdown
	tgBot := bot.NewBot(tgClient, store, cfg.TelegramChatID)
	go tgBot.Start(ctx)

	srv := api.NewServer(store)
	go func() {
		<-ctx.Done()
		log.Info().Msg("shutting down gracefully...")
		_ = srv.Shutdown()
	}()

	if err := api.Listen(srv, cfg.ServerPort); err != nil {
		log.Error().Err(err).Msg("API server stopped")
	}
}
