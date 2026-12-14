"""Versioned Pydantic v2 contracts for LVTrade-Research <-> LV Trade Bot."""

from __future__ import annotations

from datetime import datetime, timedelta, timezone
from enum import Enum
from typing import Any, Generic, TypeVar
from uuid import uuid4

from pydantic import BaseModel, ConfigDict, Field, model_validator

SCHEMA_VERSION = "1.0.0"

PayloadT = TypeVar("PayloadT", bound=BaseModel)


def utc_now() -> datetime:
    """Return timezone-aware UTC timestamp."""
    return datetime.now(timezone.utc)


class TrendDirection(str, Enum):
    BULLISH = "bullish"
    BEARISH = "bearish"
    NEUTRAL = "neutral"


class MarketRegime(str, Enum):
    BULL_TRENDING = "bull_trending"
    BEAR_TRENDING = "bear_trending"
    SIDEWAYS_RANGE = "sideways_range"
    HIGH_VOLATILITY = "high_volatility"


class SentimentLabel(str, Enum):
    POSITIVE = "positive"
    NEGATIVE = "negative"
    NEUTRAL = "neutral"


class ActionRecommendation(str, Enum):
    BUY = "buy"
    SELL = "sell"
    HOLD = "hold"
    REDUCE_RISK = "reduce_risk"


class MarketEventSeverity(str, Enum):
    INFO = "info"
    WARNING = "warning"
    CRITICAL = "critical"


class OHLCVBar(BaseModel):
    """Single OHLCV market bar."""

    model_config = ConfigDict(extra="forbid")

    timestamp: datetime
    open: float = Field(gt=0.0)
    high: float = Field(gt=0.0)
    low: float = Field(gt=0.0)
    close: float = Field(gt=0.0)
    volume: float = Field(ge=0.0)

    @model_validator(mode="after")
    def validate_ohlc_bounds(self) -> "OHLCVBar":
        if self.high < max(self.open, self.close, self.low):
            raise ValueError("high must be >= open, close, and low")
        if self.low > min(self.open, self.close, self.high):
            raise ValueError("low must be <= open, close, and high")
        return self


class TradeRecord(BaseModel):
    """Historical trade log entry from LV Trade Bot."""

    model_config = ConfigDict(extra="ignore")

    trade_id: str
    symbol: str
    side: str = Field(pattern="^(buy|sell|long|short)$")
    entry_time: datetime
    exit_time: datetime
    entry_price: float = Field(gt=0.0)
    exit_price: float = Field(gt=0.0)
    quantity: float = Field(gt=0.0)
    pnl: float
    fees: float = Field(default=0.0, ge=0.0)
    strategy_id: str = Field(default="default")
    regime_at_entry: MarketRegime | None = None


class NewsItem(BaseModel):
    """Normalized news or social media item for sentiment analysis."""

    model_config = ConfigDict(extra="ignore")

    source: str
    title: str
    body: str = Field(default="")
    published_at: datetime = Field(default_factory=utc_now)
    symbols: list[str] = Field(default_factory=list)
    author_credibility: float = Field(default=0.7, ge=0.0, le=1.0)


class TrendRequest(BaseModel):
    """Request payload for market trend & regime analysis."""

    symbol: str = Field(min_length=1)
    timeframe: str = Field(default="1h")
    bars: list[OHLCVBar] = Field(min_length=20)
    correlation_id: str | None = None


class TrendSignal(BaseModel):
    """Trend and regime insight emitted to the trading bot."""

    symbol: str
    timeframe: str
    direction: TrendDirection
    regime: MarketRegime
    action: ActionRecommendation
    confidence: float = Field(ge=0.0, le=1.0)
    momentum_score: float = Field(ge=-1.0, le=1.0)
    ema_fast: float
    ema_slow: float
    rsi_14: float = Field(ge=0.0, le=100.0)
    realized_volatility: float = Field(ge=0.0)
    model_version: str = Field(default="trend-ensemble-v1")


class RiskSizingRequest(BaseModel):
    """Request payload for risk analysis and position sizing."""

    symbol: str = Field(min_length=1)
    portfolio_equity: float = Field(gt=0.0)
    entry_price: float = Field(gt=0.0)
    stop_loss_price: float | None = Field(default=None, gt=0.0)
    returns: list[float] = Field(min_length=20)
    win_rate_estimate: float = Field(default=0.52, gt=0.0, lt=1.0)
    reward_to_risk_ratio: float = Field(default=1.5, gt=0.0)
    max_position_fraction: float | None = Field(default=None, gt=0.0, le=1.0)
    correlation_id: str | None = None


class RiskSizingRecommendation(BaseModel):
    """Risk metrics and recommended position sizing."""

    symbol: str
    volatility_annualized: float = Field(ge=0.0)
    var_95: float = Field(ge=0.0)
    cvar_95: float = Field(ge=0.0)
    max_drawdown: float = Field(ge=0.0, le=1.0)
    kelly_raw_fraction: float = Field(ge=0.0, le=1.0)
    recommended_position_fraction: float = Field(ge=0.0, le=1.0)
    recommended_notional: float = Field(ge=0.0)
    recommended_units: float = Field(ge=0.0)
    risk_warnings: list[str] = Field(default_factory=list)


class SentimentRequest(BaseModel):
    """Request payload for news and social media sentiment scoring."""

    symbol: str = Field(min_length=1)
    items: list[NewsItem] = Field(min_length=1)
    half_life_hours: float = Field(default=12.0, gt=0.0)
    correlation_id: str | None = None


class LiveSentimentRequest(BaseModel):
    """Request payload to fetch live news via Tavily and compute sentiment."""

    symbol: str = Field(min_length=1)
    query: str | None = None
    topic: str = Field(default="news", pattern="^(general|news|finance)$")
    days: int = Field(default=3, ge=1, le=30)
    max_results: int = Field(default=8, ge=1, le=20)
    half_life_hours: float = Field(default=12.0, gt=0.0)
    correlation_id: str | None = None


class SentimentInsight(BaseModel):
    """Aggregated sentiment score and driver breakdown."""

    symbol: str
    score: float = Field(ge=-1.0, le=1.0)
    label: SentimentLabel
    confidence: float = Field(ge=0.0, le=1.0)
    item_count: int = Field(ge=0)
    positive_ratio: float = Field(ge=0.0, le=1.0)
    negative_ratio: float = Field(ge=0.0, le=1.0)
    top_drivers: list[str] = Field(default_factory=list)


class PortfolioOptimizationRequest(BaseModel):
    """Request payload for continuous portfolio optimization."""

    symbols: list[str] = Field(min_length=2)
    returns_matrix: dict[str, list[float]]
    current_weights: dict[str, float] | None = None
    max_weight_per_asset: float = Field(default=0.5, gt=0.0, le=1.0)
    risk_aversion: float = Field(default=2.0, gt=0.0)
    rebalance_threshold: float = Field(default=0.03, ge=0.0, le=1.0)
    correlation_id: str | None = None

    @model_validator(mode="after")
    def validate_matrix_alignment(self) -> "PortfolioOptimizationRequest":
        lengths = {len(self.returns_matrix.get(sym, [])) for sym in self.symbols}
        if len(lengths) != 1 or next(iter(lengths)) < 20:
            raise ValueError("Each symbol in returns_matrix must have equal length >= 20")
        return self


class PortfolioAllocationSuggestion(BaseModel):
    """Recommended portfolio target weights and rebalance deltas."""

    target_weights: dict[str, float]
    weight_deltas: dict[str, float]
    rebalance_recommended: bool
    expected_annual_return: float
    expected_annual_volatility: float = Field(ge=0.0)
    sharpe_ratio: float
    diversification_ratio: float = Field(ge=0.0)


class TradeMiningRequest(BaseModel):
    """Request payload for historical trade log mining."""

    strategy_id: str = Field(default="all")
    trades: list[TradeRecord] = Field(min_length=1)
    correlation_id: str | None = None


class StrategyMiningInsight(BaseModel):
    """Strategy diagnostics mined from historical trades."""

    strategy_id: str
    total_trades: int = Field(ge=0)
    win_rate: float = Field(ge=0.0, le=1.0)
    profit_factor: float = Field(ge=0.0)
    expectancy_per_trade: float
    total_net_pnl: float
    max_consecutive_losses: int = Field(ge=0)
    best_symbol: str | None = None
    worst_symbol: str | None = None
    regime_breakdown: dict[str, dict[str, float]] = Field(default_factory=dict)
    recommendations: list[str] = Field(default_factory=list)


class MarketEventNotification(BaseModel):
    """Significant market event sent by LV Trade Bot to trigger research updates."""

    event_type: str = Field(min_length=1)
    symbol: str = Field(min_length=1)
    severity: MarketEventSeverity = Field(default=MarketEventSeverity.WARNING)
    price: float | None = Field(default=None, gt=0.0)
    realized_move_pct: float | None = None
    details: dict[str, Any] = Field(default_factory=dict)
    occurred_at: datetime = Field(default_factory=utc_now)
    correlation_id: str | None = None


class MarketEventAck(BaseModel):
    """Acknowledgement returned when a market event is queued for research."""

    accepted: bool
    event_id: str
    topic: str
    triggered_actions: list[str] = Field(default_factory=list)


class InsightEnvelope(BaseModel, Generic[PayloadT]):
    """Standard cross-service envelope with schema version, tracing, and TTL."""

    schema_version: str = Field(default=SCHEMA_VERSION)
    event_id: str = Field(default_factory=lambda: str(uuid4()))
    correlation_id: str = Field(default_factory=lambda: str(uuid4()))
    producer: str = Field(default="lvtrade-research")
    generated_at: datetime = Field(default_factory=utc_now)
    ttl_seconds: int = Field(default=300, ge=1)
    expires_at: datetime | None = None
    payload: PayloadT

    @model_validator(mode="after")
    def populate_expiry(self) -> "InsightEnvelope[PayloadT]":
        if self.expires_at is None:
            self.expires_at = self.generated_at + timedelta(seconds=self.ttl_seconds)
        return self

    def is_expired(self, at_time: datetime | None = None) -> bool:
        """Return True if the insight has passed its TTL expiration."""
        check_time = at_time or utc_now()
        assert self.expires_at is not None
        return check_time > self.expires_at
