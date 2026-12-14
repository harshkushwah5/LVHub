"""Six specialized leaf agents reading Shared Research Core and reporting directly to Research Manager."""

from __future__ import annotations

from typing import Any

from src.agents.base import TrackedComponent
from src.analytics.risk_sizing import analyze_risk_and_sizing
from src.analytics.sentiment_analyzer import analyze_sentiment
from src.analytics.strategy_tester import run_strategy_backtest
from src.analytics.trade_miner import mine_trade_history
from src.analytics.trend_analyzer import analyze_trend
from src.core.shared_core import SharedResearchCore
from src.data_ingestion.social_loader import normalize_social_posts
from src.data_ingestion.tavily_news import TavilyNewsClient, TavilyNotConfiguredError
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor
from src.preprocessing.cleaning import clean_ohlcv_dataframe
from src.preprocessing.features import bars_to_dataframe, compute_technical_features
from src.schemas.contracts import (
    NewsItem,
    RiskSizingRecommendation,
    RiskSizingRequest,
    SentimentInsight,
    SentimentLabel,
    SentimentRequest,
    StrategyMiningInsight,
    TradeMiningRequest,
    TrendRequest,
    TrendSignal,
)
from src.schemas.multi_agent import (
    BacktestRequest,
    BacktestResult,
    ComponentRole,
    ResearchTaskRequest,
)


class MarketTrendAgent(TrackedComponent):
    """Market Intelligence group: analyzes market trends and key indicators."""

    def __init__(self, health_monitor: HealthMonitor, audit_analyzer: LogAuditAnalyzer) -> None:
        super().__init__("MarketTrendAgent", ComponentRole.AGENT, health_monitor, audit_analyzer)

    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> TrendSignal:
        async def _work() -> TrendSignal:
            return analyze_trend(
                TrendRequest(
                    symbol=task.symbol,
                    timeframe=task.timeframe,
                    bars=task.bars,
                    correlation_id=correlation_id,
                )
            )

        return await self.execute_tracked(
            correlation_id=correlation_id,
            action="analyze_market_trend",
            data_sources=["shared_core.market_ohlcv"],
            fn=_work,
            summary_fn=lambda s: f"direction={s.direction.value}, regime={s.regime.value}, conf={s.confidence}",
        )


class NewsSentimentAgent(TrackedComponent):
    """Market Intelligence group: processes news and analyzes market sentiment."""

    def __init__(
        self,
        health_monitor: HealthMonitor,
        audit_analyzer: LogAuditAnalyzer,
        tavily_client: TavilyNewsClient | None = None,
    ) -> None:
        super().__init__("NewsSentimentAgent", ComponentRole.AGENT, health_monitor, audit_analyzer)
        self.tavily_client = tavily_client

    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> dict[str, Any]:
        warnings: list[str] = []
        sources_used: list[str] = []

        async def _work() -> dict[str, Any]:
            items: list[NewsItem] = list(task.news_items)
            if items:
                sources_used.append("shared_core.news_items")

            if task.social_posts:
                items.extend(normalize_social_posts(task.social_posts, default_symbol=task.symbol))
                sources_used.append("shared_core.social_streams")

            if task.use_live_tavily and self.tavily_client is not None:
                try:
                    live_items = await self.tavily_client.fetch_news(symbol=task.symbol)
                    items.extend(live_items)
                    sources_used.append("shared_core.tavily_news")
                except TavilyNotConfiguredError:
                    warnings.append("Tavily live fetch skipped: TAVILY_API_KEY not configured.")
                except Exception as exc:  # noqa: BLE001
                    warnings.append(f"Tavily live fetch failed gracefully: {exc}")

            if not items:
                insight = SentimentInsight(
                    symbol=task.symbol,
                    score=0.0,
                    label=SentimentLabel.NEUTRAL,
                    confidence=0.1,
                    item_count=0,
                    positive_ratio=0.0,
                    negative_ratio=0.0,
                    top_drivers=[],
                )
            else:
                insight = analyze_sentiment(
                    SentimentRequest(
                        symbol=task.symbol,
                        items=items,
                        correlation_id=correlation_id,
                    )
                )
            return {"sentiment": insight.model_dump(mode="json"), "warnings": warnings}

        return await self.execute_tracked(
            correlation_id=correlation_id,
            action="analyze_news_and_social_sentiment",
            data_sources=sources_used or ["shared_core.none"],
            fn=_work,
            summary_fn=lambda d: f"label={d['sentiment']['label']}, score={d['sentiment']['score']}",
        )


class HistoricalDataAgent(TrackedComponent):
    """Research & Testing group: curates historical data and publishes Shared Core quality status."""

    def __init__(
        self,
        health_monitor: HealthMonitor,
        audit_analyzer: LogAuditAnalyzer,
        shared_core: SharedResearchCore,
    ) -> None:
        super().__init__("HistoricalDataAgent", ComponentRole.AGENT, health_monitor, audit_analyzer)
        self.shared_core = shared_core

    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> dict[str, Any]:
        async def _work() -> dict[str, Any]:
            raw_df = bars_to_dataframe(task.bars)
            cleaned_df = clean_ohlcv_dataframe(raw_df)
            feat_df = compute_technical_features(cleaned_df)
            quality = self.shared_core.publish_quality_status(
                bars=task.bars,
                news_items=task.news_items,
            )
            outliers_clipped = int(cleaned_df["outlier_clipped"].sum())
            latest = feat_df.iloc[-1]
            return {
                "bars_count": len(cleaned_df),
                "outliers_clipped": outliers_clipped,
                "latest_close": round(float(latest["close"]), 6),
                "atr_14": round(float(latest["atr_14"]), 6),
                "quality_status": quality.model_dump(mode="json"),
            }

        return await self.execute_tracked(
            correlation_id=correlation_id,
            action="curate_historical_data",
            data_sources=["shared_core.market_ohlcv", "shared_core.feature_pipeline"],
            fn=_work,
            summary_fn=lambda d: f"bars={d['bars_count']}, quality_passed={d['quality_status']['passed']}",
        )


class StrategyTestingAgent(TrackedComponent):
    """Research & Testing group: backtests strategies and scores out-of-sample/walk-forward results."""

    def __init__(self, health_monitor: HealthMonitor, audit_analyzer: LogAuditAnalyzer) -> None:
        super().__init__("StrategyTestingAgent", ComponentRole.AGENT, health_monitor, audit_analyzer)

    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> BacktestResult:
        async def _work() -> BacktestResult:
            return run_strategy_backtest(
                BacktestRequest(
                    symbol=task.symbol,
                    timeframe=task.timeframe,
                    bars=task.bars,
                    stop_loss_pct=task.stop_loss_pct,
                    correlation_id=correlation_id,
                )
            )

        return await self.execute_tracked(
            correlation_id=correlation_id,
            action="backtest_strategy",
            data_sources=["shared_core.market_ohlcv"],
            fn=_work,
            summary_fn=lambda b: f"strategy={b.strategy_name}, sharpe={b.annualized_sharpe}, passed={b.passed_validation}",
        )


class RiskAgent(TrackedComponent):
    """Risk & Trades group: assesses exposure, drawdown, and risk limits."""

    def __init__(self, health_monitor: HealthMonitor, audit_analyzer: LogAuditAnalyzer) -> None:
        super().__init__("RiskAgent", ComponentRole.AGENT, health_monitor, audit_analyzer)

    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> RiskSizingRecommendation:
        async def _work() -> RiskSizingRecommendation:
            df = bars_to_dataframe(task.bars)
            returns = df["close"].pct_change().dropna().tolist()
            entry_price = float(task.bars[-1].close)
            stop_price = entry_price * (1.0 - task.stop_loss_pct)
            return analyze_risk_and_sizing(
                RiskSizingRequest(
                    symbol=task.symbol,
                    portfolio_equity=task.portfolio_equity,
                    entry_price=entry_price,
                    stop_loss_price=stop_price,
                    returns=returns,
                    correlation_id=correlation_id,
                )
            )

        return await self.execute_tracked(
            correlation_id=correlation_id,
            action="assess_risk_and_sizing",
            data_sources=["shared_core.market_ohlcv"],
            fn=_work,
            summary_fn=lambda r: f"pos_frac={r.recommended_position_fraction}, var95={r.var_95}",
        )


class TradeAnalysisAgent(TrackedComponent):
    """Risk & Trades group: analyzes entries, exits, trade quality, and live LVTrade execution feedback."""

    def __init__(
        self,
        health_monitor: HealthMonitor,
        audit_analyzer: LogAuditAnalyzer,
        shared_core: SharedResearchCore,
    ) -> None:
        super().__init__("TradeAnalysisAgent", ComponentRole.AGENT, health_monitor, audit_analyzer)
        self.shared_core = shared_core

    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> dict[str, Any]:
        async def _work() -> dict[str, Any]:
            if not task.trades:
                insight = StrategyMiningInsight(
                    strategy_id="all",
                    total_trades=0,
                    win_rate=0.0,
                    profit_factor=0.0,
                    expectancy_per_trade=0.0,
                    total_net_pnl=0.0,
                    max_consecutive_losses=0,
                    recommendations=["No historical bot trades provided; relying on backtest & risk limits."],
                )
            else:
                insight = mine_trade_history(
                    TradeMiningRequest(
                        strategy_id="all",
                        trades=task.trades,
                        correlation_id=correlation_id,
                    )
                )

            fb = self.shared_core.feedback_summary(symbol=task.symbol)
            feedback_warnings: list[str] = []
            if fb.total_feedbacks > 0:
                if fb.avg_slippage_bps > 25.0:
                    feedback_warnings.append(
                        f"Execution feedback shows elevated slippage ({fb.avg_slippage_bps:.1f} bps); tighten entry limits."
                    )
                if fb.fill_rate < 0.70:
                    feedback_warnings.append(
                        f"Execution feedback fill rate degraded ({fb.fill_rate:.1%}); check order sizing/liquidity."
                    )

            return {
                "trade_insight": insight.model_dump(mode="json"),
                "execution_feedback": fb.model_dump(mode="json"),
                "feedback_warnings": feedback_warnings,
            }

        return await self.execute_tracked(
            correlation_id=correlation_id,
            action="analyze_trades_and_execution_feedback",
            data_sources=["shared_core.bot_trade_logs", "shared_core.execution_feedback"],
            fn=_work,
            summary_fn=lambda d: f"trades={d['trade_insight']['total_trades']}, feedbacks={d['execution_feedback']['total_feedbacks']}",
        )
