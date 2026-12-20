package main

import (
	"context"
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

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/logging"
	"github.com/harshkushwah5/LVHub/internal/manager"
	"github.com/harshkushwah5/LVHub/internal/riskfreeze"
	"github.com/harshkushwah5/LVHub/internal/storage"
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
			_ = fs.Parse(os.Args[2:]) // ExitOnError: Parse exits on a bad flag
		}
	case "scorecard":
		fs := flag.NewFlagSet(subcmd, flag.ExitOnError)
		fs.IntVar(&scorecardDays, "days", 30, "days of predictions to score")
		_ = fs.Parse(os.Args[2:]) // ExitOnError: Parse exits on a bad flag
	case "decisions-status":
		fs := flag.NewFlagSet(subcmd, flag.ExitOnError)
		fs.BoolVar(&decisionsJSON, "json", false, "print JSON")
		_ = fs.Parse(os.Args[2:]) // ExitOnError: Parse exits on a bad flag
	case "export-options":
		fs := flag.NewFlagSet(subcmd, flag.ExitOnError)
		fs.StringVar(&exportSymbol, "symbol", "NIFTY", "NIFTY or BANKNIFTY")
		fs.StringVar(&exportFrom, "from", "", "first IST date, YYYY-MM-DD")
		fs.StringVar(&exportTo, "to", "", "last IST date, YYYY-MM-DD (inclusive)")
		fs.StringVar(&exportOut, "out", "", "CSV file to write")
		_ = fs.Parse(os.Args[2:]) // ExitOnError: Parse exits on a bad flag
		if exportFrom == "" || exportTo == "" || exportOut == "" {
			fmt.Println("export-options needs --from, --to and --out")
			os.Exit(1)
		}
	case "freeze-risk":
		fs := flag.NewFlagSet(subcmd, flag.ExitOnError)
		fs.StringVar(&freezeReason, "reason", "", "why the risk limits are being frozen (required)")
		fs.BoolVar(&allowLooser, "allow-looser-risk", false, "accept a limit higher than the current freeze")
		_ = fs.Parse(os.Args[2:]) // ExitOnError: Parse exits on a bad flag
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
		freezeRisk(cfg, effectiveRisk, freezeReason, allowLooser)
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
		decisionsStatus(ctx, store, decisionsJSON)
		return
	}
	if subcmd == "export-options" {
		exportOptions(ctx, store, exportSymbol, exportFrom, exportTo, exportOut)
		return
	}
	if subcmd == "scorecard" {
		printScorecard(ctx, store, scorecardDays)
		return
	}

	angelClient := clients.NewAngelClient(cfg.AngelAPIKey, cfg.AngelClientCode, cfg.AngelMPIN, cfg.AngelTOTPSecret, cfg.AngelBaseURL, nil)
	if subcmd == "backfill" {
		backfillHistory(ctx, cfg, store, angelClient)
		return
	}
	serve(ctx, cfg, store, angelClient, subcmd)
}
