"""Shared configuration management for LVTrade-Research."""

from __future__ import annotations

import os
from functools import lru_cache
from pathlib import Path
from pydantic import BaseModel, Field


class Settings(BaseModel):
    """Runtime settings loaded from environment variables with safe defaults."""

    app_name: str = Field(default="lvtrade-research")
    app_env: str = Field(default="development")
    app_version: str = Field(default="0.1.0")
    log_level: str = Field(default="INFO")

    api_host: str = Field(default="0.0.0.0")
    api_port: int = Field(default=8000, ge=1, le=65535)

    data_dir: Path = Field(default=Path("data"))
    raw_data_dir: Path = Field(default=Path("data/raw"))
    processed_data_dir: Path = Field(default=Path("data/processed"))
    models_dir: Path = Field(default=Path("data/models"))

    queue_backend: str = Field(default="memory")
    queue_serializer: str = Field(default="json")
    kafka_bootstrap_servers: str = Field(default="localhost:9092")
    kafka_topic_signals: str = Field(default="research.signals.v1")
    kafka_topic_risk_alerts: str = Field(default="research.risk.alerts.v1")
    kafka_topic_market_events: str = Field(default="bot.market.events.v1")

    default_signal_ttl_seconds: int = Field(default=300, ge=1)
    max_position_fraction: float = Field(default=0.20, gt=0.0, le=1.0)
    kelly_fraction: float = Field(default=0.25, gt=0.0, le=1.0)
    risk_free_rate: float = Field(default=0.04, ge=0.0, le=0.5)
    confidence_level: float = Field(default=0.95, gt=0.5, lt=0.999)

    bot_shared_api_key: str = Field(default="dev-shared-secret-change-me")

    tavily_api_key: str = Field(default="")
    tavily_base_url: str = Field(default="https://api.tavily.com")
    tavily_timeout_seconds: float = Field(default=10.0, gt=0.0)
    tavily_cache_ttl_seconds: int = Field(default=300, ge=0)
    tavily_max_results: int = Field(default=8, ge=1, le=20)

    @classmethod
    def from_env(cls) -> "Settings":
        """Build settings from environment variables."""
        return cls(
            app_name=os.getenv("APP_NAME", "lvtrade-research"),
            app_env=os.getenv("APP_ENV", "development"),
            app_version=os.getenv("APP_VERSION", "0.1.0"),
            log_level=os.getenv("LOG_LEVEL", "INFO"),
            api_host=os.getenv("API_HOST", "0.0.0.0"),
            api_port=int(os.getenv("API_PORT", "8000")),
            data_dir=Path(os.getenv("DATA_DIR", "data")),
            raw_data_dir=Path(os.getenv("RAW_DATA_DIR", "data/raw")),
            processed_data_dir=Path(os.getenv("PROCESSED_DATA_DIR", "data/processed")),
            models_dir=Path(os.getenv("MODELS_DIR", "data/models")),
            queue_backend=os.getenv("QUEUE_BACKEND", "memory"),
            queue_serializer=os.getenv("QUEUE_SERIALIZER", "json"),
            kafka_bootstrap_servers=os.getenv("KAFKA_BOOTSTRAP_SERVERS", "localhost:9092"),
            kafka_topic_signals=os.getenv("KAFKA_TOPIC_SIGNALS", "research.signals.v1"),
            kafka_topic_risk_alerts=os.getenv("KAFKA_TOPIC_RISK_ALERTS", "research.risk.alerts.v1"),
            kafka_topic_market_events=os.getenv("KAFKA_TOPIC_MARKET_EVENTS", "bot.market.events.v1"),
            default_signal_ttl_seconds=int(os.getenv("DEFAULT_SIGNAL_TTL_SECONDS", "300")),
            max_position_fraction=float(os.getenv("MAX_POSITION_FRACTION", "0.20")),
            kelly_fraction=float(os.getenv("KELLY_FRACTION", "0.25")),
            risk_free_rate=float(os.getenv("RISK_FREE_RATE", "0.04")),
            confidence_level=float(os.getenv("CONFIDENCE_LEVEL", "0.95")),
            bot_shared_api_key=os.getenv("BOT_SHARED_API_KEY", "dev-shared-secret-change-me"),
            tavily_api_key=os.getenv("TAVILY_API_KEY", ""),
            tavily_base_url=os.getenv("TAVILY_BASE_URL", "https://api.tavily.com"),
            tavily_timeout_seconds=float(os.getenv("TAVILY_TIMEOUT_SECONDS", "10.0")),
            tavily_cache_ttl_seconds=int(os.getenv("TAVILY_CACHE_TTL_SECONDS", "300")),
            tavily_max_results=int(os.getenv("TAVILY_MAX_RESULTS", "8")),
        )


@lru_cache(maxsize=1)
def get_settings() -> Settings:
    """Return cached application settings instance."""
    return Settings.from_env()
