package config

import (
	"encoding/base32"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/spf13/viper"
)

// StrategyConfig configures a backtest strategy in config.yaml.
type StrategyConfig struct {
	Name     string `mapstructure:"name"`
	Interval string `mapstructure:"interval"`
	Sessions int    `mapstructure:"sessions"`
}

// RiskConfig holds capital and risk limits.
type RiskConfig struct {
	MaxCapital      float64 `mapstructure:"max_capital"`
	MaxPerPosition  float64 `mapstructure:"max_per_position"`
	MaxPositions    int     `mapstructure:"max_positions"`
	MaxRiskPerTrade float64 `mapstructure:"max_risk_per_trade"`
	DailyLossLimit  float64 `mapstructure:"daily_loss_limit"`
}

// RiskLimits aliases RiskConfig for risk.Manager.
type RiskLimits = RiskConfig

// ComposerConfig configures the config-driven Strategy Composer.
type ComposerConfig struct {
	Enabled                       bool    `mapstructure:"enabled"`
	MaxActiveStrategies           int     `mapstructure:"max_active_strategies"`
	MinPaperTradesBeforePromotion int     `mapstructure:"min_paper_trades_before_promotion"`
	MinEdgePctVsBaseline          float64 `mapstructure:"min_edge_pct_vs_baseline"`
	PValueThreshold               float64 `mapstructure:"p_value_threshold"`
	ReviewTimeIST                 string  `mapstructure:"review_time_ist"`
}

// ComposerAutomationConfig configures the composer's genetic automation and its safeguards.
type ComposerAutomationConfig struct {
	MaxChildrenPerWeek          int     `mapstructure:"max_children_per_week"`
	MaxChildrenPerParentPerWeek int     `mapstructure:"max_children_per_parent_per_week"`
	CrossoverProbability        float64 `mapstructure:"crossover_probability"`
	SimilarityThreshold         float64 `mapstructure:"similarity_threshold"`
	DivergenceThresholdPct      float64 `mapstructure:"divergence_threshold_pct"`
	MinTradesForOverfitCheck    int     `mapstructure:"min_trades_for_check"`
	MaxConsecutiveLosses        int     `mapstructure:"max_consecutive_losses"`
	MaxCycleMs                  int64   `mapstructure:"max_cycle_ms"`
	ThrottleDurationHours       int     `mapstructure:"throttle_duration_hours"`
}

// Config aggregates secrets from .env/env and strategy/risk config from config.yaml.
type Config struct {
	DatabaseURL            string          `mapstructure:"database_url"`
	AngelAPIKey            string          `mapstructure:"angel_api_key"`
	AngelClientCode        string          `mapstructure:"angel_client_code"`
	AngelMPIN              string          `mapstructure:"angel_mpin"`
	AngelTOTPSecret        string          `mapstructure:"angel_totp_secret"`
	AngelBaseURL           string          `mapstructure:"angel_base_url"`
	TavilyAPIKey           string          `mapstructure:"tavily_api_key"`
	TavilyBaseURL          string          `mapstructure:"tavily_base_url"`
	OpenAIAPIKey           string          `mapstructure:"openai_api_key"`
	OpenAIModel            string          `mapstructure:"openai_model"`
	OpenAIBaseURL          string          `mapstructure:"openai_base_url"`
	TelegramBotToken       string          `mapstructure:"telegram_bot_token"`
	TelegramChatID         string          `mapstructure:"telegram_chat_id"`
	LVTradeBaseURL         string          `mapstructure:"lvtrade_base_url"`
	LVTradeDataPath        string          `mapstructure:"lvtrade_data_path"`
	AppEnv                 string          `mapstructure:"app_env"`
	CFAccessTeamDomain     string          `mapstructure:"cf_access_team_domain"`
	CFAccessAud            string          `mapstructure:"cf_access_aud"`
	AdminEmails            map[string]bool `mapstructure:"-"`
	ServiceAPIKey          string          `mapstructure:"lvhub_service_api_key"`
	TelegramAllowedChatIDs []int64         `mapstructure:"-"`
	TelegramAdminChatIDs   []int64         `mapstructure:"-"`
	ServerPort             int             `mapstructure:"server_port"`
	PaperTradingEnabled    bool            `mapstructure:"paper_trading_enabled"`
	TargetRiskMultiple     float64         `mapstructure:"target_risk_multiple"`
	MaxConcurrentPositions int             `mapstructure:"max_concurrent_positions"`
	LVTradeBridgeEnabled   bool            `mapstructure:"lvtrade_bridge_enabled"`
	LVTradeBridgeDryRun    bool            `mapstructure:"lvtrade_bridge_dry_run"`
	// LVTradeBridgeCapped is set when config.yaml's lvtrade_bridge section turned off (or forced into
	// dry run) a bridge that LVTRADE_BRIDGE_ENABLED / LVTRADE_BRIDGE_DRY_RUN asked for.
	LVTradeBridgeCapped string                   `mapstructure:"-"`
	LVTradeCallbackURL  string                   `mapstructure:"lvtrade_callback_url"`
	Strategies          []StrategyConfig         `mapstructure:"strategies"`
	Risk                RiskConfig               `mapstructure:"risk"`
	Composer            ComposerConfig           `mapstructure:"composer"`
	ComposerAutomation  ComposerAutomationConfig `mapstructure:"-"`
	// AgentMinIntervalMinutes: agents.<name>.min_interval_minutes. An agent runs fresh at most once
	// per interval; in between its last report is reused for consensus.
	AgentMinIntervalMinutes map[string]int `mapstructure:"-"`
	// ConsensusMode: consensus.mode, "equal" (default) or "scored".
	ConsensusMode string `mapstructure:"-"`
	// LVTradeCalendarPath: calendar.path / LVTRADE_CALENDAR_PATH for event day classification.
	// Empty means unconfigured (non-expiry days are stored as "unknown").
	LVTradeCalendarPath string `mapstructure:"-"`
}

// Load reads .env (via Viper) and config.yaml, applying environment overrides.
func Load(configPaths ...string) (*Config, error) {
	v := viper.New()
	v.SetDefault("angel_base_url", "https://apiconnect.angelone.in")
	v.SetDefault("tavily_base_url", "https://api.tavily.com")
	v.SetDefault("openai_model", "gpt-4o-mini")
	v.SetDefault("openai_base_url", "https://api.openai.com/v1")
	v.SetDefault("lvtrade_base_url", "http://localhost:8000")
	v.SetDefault("lvtrade_data_path", "D:/harsh/Trade tool/data")
	v.SetDefault("app_env", "development")
	v.SetDefault("server.port", 8080)
	v.SetDefault("paper_trading.enabled", true)
	v.SetDefault("paper_trading.target_risk_multiple", 2.0)
	v.SetDefault("paper_trading.max_concurrent_positions", 3)
	v.SetDefault("lvtrade_bridge_enabled", false)
	v.SetDefault("lvtrade_bridge_dry_run", true)
	v.SetDefault("lvtrade_callback_url", "http://localhost:8080")
	v.SetDefault("composer.enabled", true)
	v.SetDefault("composer.max_active_strategies", 10)
	v.SetDefault("composer.min_paper_trades_before_promotion", 50)
	v.SetDefault("composer.min_edge_pct_vs_baseline", 5.0)
	v.SetDefault("composer.p_value_threshold", 0.05)
	v.SetDefault("composer.review_time_ist", "16:05")
	v.SetDefault("composer_automation.genetic.max_children_per_week", 20)
	v.SetDefault("composer_automation.genetic.max_children_per_parent_per_week", 3)
	v.SetDefault("composer_automation.genetic.crossover_probability", 0.70)
	v.SetDefault("composer_automation.genetic.similarity_threshold", 0.80)
	v.SetDefault("composer_automation.overfitting.divergence_threshold_pct", 20.0)
	v.SetDefault("composer_automation.overfitting.min_trades_for_check", 60)
	v.SetDefault("composer_automation.rollback.max_consecutive_losses", 3)
	v.SetDefault("composer_automation.cost_guard.max_cycle_ms", 5000)
	v.SetDefault("composer_automation.cost_guard.throttle_duration_hours", 1)
	v.SetDefault("consensus.mode", "equal")
	v.SetDefault("agents.news_sentiment.min_interval_minutes", 30)
	v.SetDefault("agents.strategy_tester.min_interval_minutes", 390)
	v.SetDefault("risk.max_capital", 15000.0)
	v.SetDefault("risk.max_per_position", 6500.0)
	v.SetDefault("risk.max_positions", 3)
	v.SetDefault("risk.max_risk_per_trade", 750.0)
	v.SetDefault("risk.daily_loss_limit", 2000.0)

	// Load .env secrets via Viper without logging them.
	envViper := viper.New()
	envViper.SetConfigFile(".env")
	envViper.SetConfigType("env")
	if _, err := os.Stat(".env"); err == nil {
		if err := envViper.ReadInConfig(); err == nil {
			for _, k := range envViper.AllKeys() {
				val := strings.TrimSpace(envViper.GetString(k))
				if val != "" {
					v.Set(strings.ToLower(k), val)
				}
			}
		}
	}

	// Load config.yaml for strategies and risk limits.
	if len(configPaths) > 0 && configPaths[0] != "" {
		v.SetConfigFile(configPaths[0])
	} else {
		v.SetConfigName("config")
		v.SetConfigType("yaml")
		v.AddConfigPath(".")
	}
	if err := v.MergeInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if !errors.As(err, &notFound) {
			log.Warn().Err(err).Msg("config file not read: using defaults and environment")
		}
	}

	v.AutomaticEnv()
	for _, key := range []string{
		"DATABASE_URL", "ANGEL_API_KEY", "ANGEL_CLIENT_CODE", "ANGEL_MPIN",
		"ANGEL_TOTP_SECRET", "ANGEL_BASE_URL", "TAVILY_API_KEY", "TAVILY_BASE_URL",
		"OPENAI_API_KEY", "OPENAI_MODEL", "OPENAI_BASE_URL",
		"TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID", "LVTRADE_BASE_URL",
		"APP_ENV", "CF_ACCESS_TEAM_DOMAIN", "CF_ACCESS_AUD",
		"LVHUB_ADMIN_EMAILS", "LVHUB_SERVICE_API_KEY",
		"TELEGRAM_ALLOWED_CHAT_IDS", "TELEGRAM_ADMIN_CHAT_IDS",
		"LVTRADE_BRIDGE_ENABLED", "LVTRADE_BRIDGE_DRY_RUN", "LVTRADE_CALLBACK_URL", "LVTRADE_DATA_PATH",
		"LVTRADE_CALENDAR_PATH",
		"COMPOSER_ENABLED", "COMPOSER_MAX_ACTIVE", "COMPOSER_MIN_SAMPLES", "COMPOSER_MIN_EDGE_PCT",
	} {
		if val := strings.TrimSpace(os.Getenv(key)); val != "" {
			v.Set(strings.ToLower(key), val)
		}
	}

	cfg := &Config{}
	if err := v.Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}
	cfg.AdminEmails = parseEmailSet(v.GetString("lvhub_admin_emails"))
	cfg.TelegramAllowedChatIDs = parseChatIDList(v.GetString("telegram_allowed_chat_ids"))
	if len(cfg.TelegramAllowedChatIDs) == 0 && cfg.TelegramChatID != "" {
		cfg.TelegramAllowedChatIDs = parseChatIDList(cfg.TelegramChatID)
	}
	cfg.TelegramAdminChatIDs = parseChatIDList(v.GetString("telegram_admin_chat_ids"))
	if cfg.ServerPort == 0 {
		cfg.ServerPort = v.GetInt("server.port")
	}
	if cfg.LVTradeDataPath == "" {
		cfg.LVTradeDataPath = v.GetString("backfill.lvtrade.default_path")
	}
	if !v.IsSet("paper_trading_enabled") {
		cfg.PaperTradingEnabled = v.GetBool("paper_trading.enabled")
	}
	if cfg.TargetRiskMultiple == 0 {
		cfg.TargetRiskMultiple = v.GetFloat64("paper_trading.target_risk_multiple")
	}
	if cfg.MaxConcurrentPositions == 0 {
		cfg.MaxConcurrentPositions = v.GetInt("paper_trading.max_concurrent_positions")
	}
	if v.IsSet("composer_enabled") {
		cfg.Composer.Enabled = v.GetBool("composer_enabled")
	}
	if v.IsSet("composer_max_active") {
		cfg.Composer.MaxActiveStrategies = v.GetInt("composer_max_active")
	}
	if v.IsSet("composer_min_samples") {
		cfg.Composer.MinPaperTradesBeforePromotion = v.GetInt("composer_min_samples")
	}
	if v.IsSet("composer_min_edge_pct") {
		cfg.Composer.MinEdgePctVsBaseline = v.GetFloat64("composer_min_edge_pct")
	}
	cfg.ComposerAutomation = ComposerAutomationConfig{
		MaxChildrenPerWeek:          v.GetInt("composer_automation.genetic.max_children_per_week"),
		MaxChildrenPerParentPerWeek: v.GetInt("composer_automation.genetic.max_children_per_parent_per_week"),
		CrossoverProbability:        v.GetFloat64("composer_automation.genetic.crossover_probability"),
		SimilarityThreshold:         v.GetFloat64("composer_automation.genetic.similarity_threshold"),
		DivergenceThresholdPct:      v.GetFloat64("composer_automation.overfitting.divergence_threshold_pct"),
		MinTradesForOverfitCheck:    v.GetInt("composer_automation.overfitting.min_trades_for_check"),
		MaxConsecutiveLosses:        v.GetInt("composer_automation.rollback.max_consecutive_losses"),
		MaxCycleMs:                  v.GetInt64("composer_automation.cost_guard.max_cycle_ms"),
		ThrottleDurationHours:       v.GetInt("composer_automation.cost_guard.throttle_duration_hours"),
	}
	cfg.ConsensusMode = strings.ToLower(strings.TrimSpace(v.GetString("consensus.mode")))
	cfg.LVTradeCalendarPath = strings.TrimSpace(v.GetString("lvtrade_calendar_path"))
	if cfg.LVTradeCalendarPath == "" {
		cfg.LVTradeCalendarPath = strings.TrimSpace(v.GetString("calendar.path"))
	}
	applyBridgeCeiling(cfg, v.IsSet("lvtrade_bridge.enabled"), v.GetBool("lvtrade_bridge.enabled"),
		v.IsSet("lvtrade_bridge.dry_run"), v.GetBool("lvtrade_bridge.dry_run"))
	cfg.AgentMinIntervalMinutes = map[string]int{
		"news_sentiment":  v.GetInt("agents.news_sentiment.min_interval_minutes"),
		"strategy_tester": v.GetInt("agents.strategy_tester.min_interval_minutes"),
	}
	if len(cfg.Strategies) == 0 {
		cfg.Strategies = []StrategyConfig{
			{Name: "orb", Interval: "FIVE_MINUTE", Sessions: 20},
			{Name: "vwap_bounce", Interval: "FIVE_MINUTE", Sessions: 20},
			{Name: "ma_crossover", Interval: "FIFTEEN_MINUTE", Sessions: 20},
		}
	}
	return cfg, nil
}

func parseEmailSet(raw string) map[string]bool {
	out := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		e := strings.ToLower(strings.TrimSpace(part))
		if e != "" {
			out[e] = true
		}
	}
	return out
}

func parseChatIDList(raw string) []int64 {
	var out []int64
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if id, err := strconv.ParseInt(part, 10, 64); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// ValidateSecrets verifies required secrets are non-empty, non-placeholder, and properly formatted.
func (c *Config) ValidateSecrets() error {
	if c == nil {
		return fmt.Errorf("config is nil")
	}
	placeholders := map[string]bool{
		"your_key_here": true,
		"changeme":      true,
		"test":          true,
		"placeholder":   true,
	}
	required := map[string]string{
		"DATABASE_URL":          c.DatabaseURL,
		"ANGEL_API_KEY":         c.AngelAPIKey,
		"ANGEL_CLIENT_CODE":     c.AngelClientCode,
		"ANGEL_MPIN":            c.AngelMPIN,
		"ANGEL_TOTP_SECRET":     c.AngelTOTPSecret,
		"TAVILY_API_KEY":        c.TavilyAPIKey,
		"OPENAI_API_KEY":        c.OpenAIAPIKey,
		"TELEGRAM_BOT_TOKEN":    c.TelegramBotToken,
		"LVHUB_SERVICE_API_KEY": c.ServiceAPIKey,
	}
	for name, val := range required {
		trimmed := strings.TrimSpace(val)
		if trimmed == "" {
			return fmt.Errorf("%s is required and cannot be empty", name)
		}
		if placeholders[strings.ToLower(trimmed)] {
			return fmt.Errorf("%s contains a known placeholder value", name)
		}
	}
	totp := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(c.AngelTOTPSecret), " ", ""))
	if _, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(totp, "=")); err != nil {
		return fmt.Errorf("ANGEL_TOTP_SECRET is not valid Base32: %w", err)
	}
	if len(strings.TrimSpace(c.ServiceAPIKey)) < 32 {
		return fmt.Errorf("LVHUB_SERVICE_API_KEY must be at least 32 characters")
	}
	return nil
}

// applyBridgeCeiling makes config.yaml's lvtrade_bridge section a ceiling on the environment
// switches: the bridge runs only if both config.yaml and LVTRADE_BRIDGE_ENABLED enable it, and it
// runs in dry run if either config.yaml or LVTRADE_BRIDGE_DRY_RUN asks for dry run. It can only
// turn the bridge off or into dry run, never on. Runtime admin commands (API, Telegram) are unchanged.
func applyBridgeCeiling(cfg *Config, enabledSet, yamlEnabled, dryRunSet, yamlDryRun bool) {
	if enabledSet && !yamlEnabled && cfg.LVTradeBridgeEnabled {
		cfg.LVTradeBridgeEnabled = false
		cfg.LVTradeBridgeCapped = "lvtrade_bridge.enabled is false in config.yaml: bridge kept disabled although the environment enables it"
	}
	if dryRunSet && yamlDryRun && !cfg.LVTradeBridgeDryRun {
		cfg.LVTradeBridgeDryRun = true
		if cfg.LVTradeBridgeCapped == "" {
			cfg.LVTradeBridgeCapped = "lvtrade_bridge.dry_run is true in config.yaml: bridge kept in dry run although the environment turns dry run off"
		}
	}
}
