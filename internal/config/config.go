package config

import (
	"fmt"
	"os"
	"strings"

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

// RiskLimits aliases RiskConfig for RiskManagerV2.
type RiskLimits = RiskConfig

// Config aggregates secrets from .env/env and strategy/risk config from config.yaml.
type Config struct {
	DatabaseURL      string           `mapstructure:"database_url"`
	AngelAPIKey      string           `mapstructure:"angel_api_key"`
	AngelClientCode  string           `mapstructure:"angel_client_code"`
	AngelMPIN        string           `mapstructure:"angel_mpin"`
	AngelTOTPSecret  string           `mapstructure:"angel_totp_secret"`
	AngelBaseURL     string           `mapstructure:"angel_base_url"`
	TavilyAPIKey     string           `mapstructure:"tavily_api_key"`
	TavilyBaseURL    string           `mapstructure:"tavily_base_url"`
	OpenAIAPIKey     string           `mapstructure:"openai_api_key"`
	OpenAIModel      string           `mapstructure:"openai_model"`
	OpenAIBaseURL    string           `mapstructure:"openai_base_url"`
	TelegramBotToken string           `mapstructure:"telegram_bot_token"`
	TelegramChatID   string           `mapstructure:"telegram_chat_id"`
	LVTradeBaseURL   string           `mapstructure:"lvtrade_base_url"`
	ServerPort       int              `mapstructure:"server_port"`
	Strategies       []StrategyConfig `mapstructure:"strategies"`
	Risk             RiskConfig       `mapstructure:"risk"`
}

// Load reads .env (via Viper) and config.yaml, applying environment overrides.
func Load(configPaths ...string) (*Config, error) {
	v := viper.New()
	v.SetDefault("angel_base_url", "https://apiconnect.angelone.in")
	v.SetDefault("tavily_base_url", "https://api.tavily.com")
	v.SetDefault("openai_model", "gpt-4o-mini")
	v.SetDefault("openai_base_url", "https://api.openai.com/v1")
	v.SetDefault("lvtrade_base_url", "http://localhost:8000")
	v.SetDefault("server.port", 8080)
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
	_ = v.MergeInConfig()

	v.AutomaticEnv()
	for _, key := range []string{
		"DATABASE_URL", "ANGEL_API_KEY", "ANGEL_CLIENT_CODE", "ANGEL_MPIN",
		"ANGEL_TOTP_SECRET", "ANGEL_BASE_URL", "TAVILY_API_KEY", "TAVILY_BASE_URL",
		"OPENAI_API_KEY", "OPENAI_MODEL", "OPENAI_BASE_URL",
		"TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID", "LVTRADE_BASE_URL",
	} {
		if val := strings.TrimSpace(os.Getenv(key)); val != "" {
			v.Set(strings.ToLower(key), val)
		}
	}

	cfg := &Config{}
	if err := v.Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}
	if cfg.ServerPort == 0 {
		cfg.ServerPort = v.GetInt("server.port")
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
