"""Six specialized leaf agents reading Shared Research Core and reporting directly to Research Manager."""

from __future__ import annotations

import asyncio
import csv
import json
import sqlite3
from collections import defaultdict
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from src.agents.base import BaseAgent
from src.analytics.risk_sizing import analyze_risk_and_sizing
from src.analytics.sentiment_analyzer import analyze_sentiment
from src.analytics.strategy_tester import (
    SUPPORTED_STRATEGIES,
    run_strategy_backtest,
    run_walk_forward_validation,
)
from src.analytics.trade_miner import mine_trade_history
from src.analytics.trend_analyzer import analyze_trend
from src.core.shared_core import SharedResearchCore
from src.data_ingestion.openai_summarizer import OpenAINotConfiguredError, OpenAISummarizer
from src.data_ingestion.social_loader import normalize_social_posts
from src.data_ingestion.tavily_news import TavilyNewsClient, TavilyNotConfiguredError
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor
from src.preprocessing.cleaning import clean_ohlcv_dataframe
from src.preprocessing.features import bars_to_dataframe, compute_technical_features
from src.schemas.contracts import (
    NewsItem,
    OHLCVBar,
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
    ResearchTaskRequest,
)


def _compute_group_stats(trades: list[dict[str, Any]]) -> dict[str, Any]:
    """Compute win rate, average P&L, drawdown, and best/worst trade P&L."""
    if not trades:
        return {
            "total_trades": 0,
            "win_rate": 0.0,
            "avg_pnl": 0.0,
            "total_pnl": 0.0,
            "best_trade_pnl": 0.0,
            "worst_trade_pnl": 0.0,
            "max_drawdown": 0.0,
            "max_consecutive_losses": 0,
            "profit_factor": 0.0,
        }
    pnls = [float(t["pnl"]) for t in trades]
    wins = [p for p in pnls if p > 0]
    losses = [abs(p) for p in pnls if p < 0]
    total = len(pnls)
    total_pnl = sum(pnls)

    # Cumulative equity curve drawdown & consecutive loss streak
    cum = 0.0
    peak = 0.0
    max_dd = 0.0
    streak = 0
    max_streak = 0
    for p in pnls:
        cum += p
        if cum > peak:
            peak = cum
        dd = peak - cum
        if dd > max_dd:
            max_dd = dd
        if p < 0:
            streak += 1
            if streak > max_streak:
                max_streak = streak
        else:
            streak = 0

    if losses:
        profit_factor = sum(wins) / sum(losses)
    elif wins:
        profit_factor = 99.0
    else:
        profit_factor = 0.0

    return {
        "total_trades": total,
        "win_rate": round(len(wins) / total, 4),
        "avg_pnl": round(total_pnl / total, 4),
        "total_pnl": round(total_pnl, 4),
        "best_trade_pnl": round(max(pnls), 4),
        "worst_trade_pnl": round(min(pnls), 4),
        "max_drawdown": round(max_dd, 4),
        "max_consecutive_losses": max_streak,
        "profit_factor": round(profit_factor, 4),
    }


class MarketTrendAgent(BaseAgent):
    """Market Intelligence group: analyzes market trends and key indicators."""

    def __init__(self, health_monitor: HealthMonitor, audit_analyzer: LogAuditAnalyzer) -> None:
        super().__init__("MarketTrendAgent", health_monitor, audit_analyzer)

    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> TrendSignal:
        """Analyze market trend and regime from OHLCV bars."""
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


class NewsSentimentAgent(BaseAgent):
    """Market Intelligence group: processes news and analyzes market sentiment."""

    def __init__(
        self,
        health_monitor: HealthMonitor,
        audit_analyzer: LogAuditAnalyzer,
        tavily_client: TavilyNewsClient | None = None,
        openai_summarizer: OpenAISummarizer | None = None,
        shared_core: SharedResearchCore | None = None,
    ) -> None:
        super().__init__("NewsSentimentAgent", health_monitor, audit_analyzer)
        self.tavily_client = tavily_client
        self.openai_summarizer = openai_summarizer
        self.shared_core = shared_core

    async def run_daily_news_pipeline(
        self,
        watchlist: list[str] | None = None,
        cache_dir: str | Path = Path("data/raw/news"),
        report_date: str | None = None,
        cost_tracker: Any | None = None,
    ) -> dict[str, Any]:
        """Fetch daily cached NSE/NIFTY news, classify top 5 via OpenAI (or lexicon fallback), and store in DB."""
        resolved_date = report_date or datetime.now(timezone.utc).strftime("%Y-%m-%d")
        items: list[NewsItem] = []
        cache_file: Path | None = None
        from_cache = False

        if self.tavily_client is not None:
            items, cache_file, from_cache = await self.tavily_client.fetch_daily_market_news(
                watchlist=watchlist,
                cache_dir=cache_dir,
                report_date=resolved_date,
                cost_tracker=cost_tracker,
            )

        if not items:
            return {
                "date": resolved_date,
                "from_cache": from_cache,
                "cache_file": str(cache_file) if cache_file else None,
                "overall_score": 0.0,
                "overall_label": "NEUTRAL",
                "articles": [],
            }

        sentiment_bundle: dict[str, Any] | None = None
        if self.openai_summarizer is not None:
            try:
                sentiment_bundle = await self.openai_summarizer.analyze_top_articles(
                    items, max_articles=5, cost_tracker=cost_tracker
                )
            except OpenAINotConfiguredError:
                sentiment_bundle = None

        if sentiment_bundle is None:
            articles: list[dict[str, Any]] = []
            for item in items[:5]:
                ins = analyze_sentiment(SentimentRequest(symbol="NIFTY50", items=[item]))
                lbl = "BULLISH" if ins.score >= 0.15 else ("BEARISH" if ins.score <= -0.15 else "NEUTRAL")
                articles.append(
                    {
                        "headline": item.title,
                        "source": item.source,
                        "sentiment": lbl,
                        "score": round(ins.score, 4),
                        "summary": item.body[:200] or item.title,
                    }
                )
            avg_score = round(sum(a["score"] for a in articles) / len(articles), 4) if articles else 0.0
            overall_label = "BULLISH" if avg_score >= 0.15 else ("BEARISH" if avg_score <= -0.15 else "NEUTRAL")
            sentiment_bundle = {
                "overall_score": avg_score,
                "overall_label": overall_label,
                "articles": articles,
            }

        if self.shared_core is not None and self.shared_core.has_persistence:
            await self.shared_core.save_news_sentiment_records(
                report_date=resolved_date,
                articles=sentiment_bundle["articles"],
            )

        return {
            "date": resolved_date,
            "from_cache": from_cache,
            "cache_file": str(cache_file) if cache_file else None,
            **sentiment_bundle,
        }

    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> dict[str, Any]:
        """Aggregate news/social items (and optional live Tavily search) and score sentiment."""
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


class HistoricalDataAgent(BaseAgent):
    """Research & Testing group: curates historical data, mines LVTrade DB read-only, and publishes quality status."""

    def __init__(
        self,
        health_monitor: HealthMonitor,
        audit_analyzer: LogAuditAnalyzer,
        shared_core: SharedResearchCore,
        lvtrade_db_path: str | Path | None = None,
    ) -> None:
        super().__init__("HistoricalDataAgent", health_monitor, audit_analyzer)
        self.shared_core = shared_core
        self.lvtrade_db_path = Path(lvtrade_db_path) if lvtrade_db_path is not None else None

    @staticmethod
    def _read_lvtrade_trades_sync(
        db_path: Path, table_name: str | None = None
    ) -> list[dict[str, Any]]:
        """Open LVTrade SQLite database in read-only mode and normalize trade rows."""
        if not db_path.is_file():
            raise FileNotFoundError(f"LVTrade database not found: {db_path}")

        uri = f"file:{db_path.resolve()}?mode=ro"
        conn = sqlite3.connect(uri, uri=True, timeout=5.0)
        conn.row_factory = sqlite3.Row
        try:
            tables = [
                r[0]
                for r in conn.execute(
                    "SELECT name FROM sqlite_master WHERE type='table'"
                ).fetchall()
            ]
            if not tables:
                return []

            target_table = table_name
            if target_table is None:
                for candidate in ("trades", "paper_trades", "shadow_trades", "swing_trades"):
                    if candidate in tables:
                        target_table = candidate
                        break
            if target_table is None:
                for tbl in tables:
                    cols = {
                        c[1].lower()
                        for c in conn.execute(f'PRAGMA table_info("{tbl}")').fetchall()
                    }
                    if cols & {"pnl", "net_pnl", "realized_pnl"}:
                        target_table = tbl
                        break
            if target_table is None:
                return []

            rows = conn.execute(f'SELECT * FROM "{target_table}"').fetchall()
            normalized: list[dict[str, Any]] = []
            for row in rows:
                d = {k.lower(): row[k] for k in row.keys()}
                pnl_val = d.get("pnl", d.get("net_pnl", d.get("realized_pnl", 0.0)))
                if pnl_val is None:
                    continue
                normalized.append(
                    {
                        "symbol": str(d.get("symbol") or d.get("ticker") or "UNKNOWN"),
                        "strategy": str(
                            d.get("strategy_id")
                            or d.get("strategy")
                            or d.get("strategy_name")
                            or d.get("mode")
                            or "default"
                        ),
                        "pnl": float(pnl_val),
                        "entry_time": d.get("entry_time") or d.get("created_at"),
                        "exit_time": d.get("exit_time") or d.get("closed_at"),
                    }
                )
            return normalized
        finally:
            conn.close()

    @staticmethod
    def _read_lvtrade_daily_summary_sync(db_path: Path) -> list[dict[str, Any]]:
        """Read daily_summary rows from LVTrade SQLite DB in read-only mode."""
        if not db_path.is_file():
            return []
        uri = f"file:{db_path.resolve()}?mode=ro"
        conn = sqlite3.connect(uri, uri=True, timeout=5.0)
        conn.row_factory = sqlite3.Row
        try:
            tables = {
                r[0]
                for r in conn.execute(
                    "SELECT name FROM sqlite_master WHERE type='table'"
                ).fetchall()
            }
            if "daily_summary" not in tables:
                return []
            rows = conn.execute("SELECT * FROM daily_summary ORDER BY date DESC").fetchall()
            return [{k: row[k] for k in row.keys()} for row in rows]
        finally:
            conn.close()

    async def fetch_lvtrade_daily_summary(
        self, db_path: str | Path | None = None
    ) -> list[dict[str, Any]]:
        """Fetch daily_summary rows from LVTrade's SQLite database in read-only mode."""
        resolved = Path(db_path) if db_path is not None else self.lvtrade_db_path
        if resolved is None:
            raise ValueError("lvtrade_db_path is not configured.")
        return await asyncio.to_thread(self._read_lvtrade_daily_summary_sync, resolved)

    async def fetch_lvtrade_trades(
        self,
        db_path: str | Path | None = None,
        table_name: str | None = None,
    ) -> list[dict[str, Any]]:
        """Fetch historical trades from LVTrade's SQLite database in read-only mode."""
        resolved = Path(db_path) if db_path is not None else self.lvtrade_db_path
        if resolved is None:
            raise ValueError("lvtrade_db_path is not configured.")
        return await asyncio.to_thread(self._read_lvtrade_trades_sync, resolved, table_name)

    @staticmethod
    def compute_trade_stats(trades: list[dict[str, Any]]) -> dict[str, Any]:
        """Compute overall and per-strategy statistics from normalized trade records."""
        overall = _compute_group_stats(trades)
        by_strategy_groups: dict[str, list[dict[str, Any]]] = defaultdict(list)
        for trade in trades:
            by_strategy_groups[str(trade.get("strategy") or "default")].append(trade)

        by_strategy = {
            strat: _compute_group_stats(group)
            for strat, group in sorted(by_strategy_groups.items())
        }
        return {
            **overall,
            "by_strategy": by_strategy,
        }

    async def ingest_lvtrade_history(
        self,
        db_path: str | Path | None = None,
        table_name: str | None = None,
    ) -> dict[str, Any]:
        """Fetch LVTrade trades read-only, compute stats, and store results in LVHub's database."""
        resolved = Path(db_path) if db_path is not None else self.lvtrade_db_path
        if resolved is None:
            raise ValueError("lvtrade_db_path is not configured.")

        trades = await self.fetch_lvtrade_trades(db_path=resolved, table_name=table_name)
        daily_summary = await self.fetch_lvtrade_daily_summary(db_path=resolved)
        stats = self.compute_trade_stats(trades)
        stats["daily_summary_count"] = len(daily_summary)
        stats["daily_summary"] = daily_summary[:10]

        if self.shared_core.has_persistence:
            await self.shared_core.save_historical_stats(
                source_db=str(resolved),
                strategy_id="all",
                stats=stats,
            )
            for strat, strat_stats in stats["by_strategy"].items():
                await self.shared_core.save_historical_stats(
                    source_db=str(resolved),
                    strategy_id=strat,
                    stats=strat_stats,
                )
        return stats

    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> dict[str, Any]:
        """Clean OHLCV bars, compute features, publish quality status, and optionally mine LVTrade DB."""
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
            result: dict[str, Any] = {
                "bars_count": len(cleaned_df),
                "outliers_clipped": outliers_clipped,
                "latest_close": round(float(latest["close"]), 6),
                "atr_14": round(float(latest["atr_14"]), 6),
                "quality_status": quality.model_dump(mode="json"),
            }
            if self.lvtrade_db_path is not None and self.lvtrade_db_path.is_file():
                result["lvtrade_history_stats"] = await self.ingest_lvtrade_history(self.lvtrade_db_path)
            return result

        return await self.execute_tracked(
            correlation_id=correlation_id,
            action="curate_historical_data",
            data_sources=["shared_core.market_ohlcv", "shared_core.feature_pipeline"],
            fn=_work,
            summary_fn=lambda d: f"bars={d['bars_count']}, quality_passed={d['quality_status']['passed']}",
        )


class StrategyTestingAgent(BaseAgent):
    """Research & Testing group: backtests strategies, compares variants, and reads LVTrade harness outputs."""

    def __init__(
        self,
        health_monitor: HealthMonitor,
        audit_analyzer: LogAuditAnalyzer,
        shared_core: SharedResearchCore | None = None,
    ) -> None:
        super().__init__("StrategyTestingAgent", health_monitor, audit_analyzer)
        self.shared_core = shared_core

    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> BacktestResult:
        """Backtest the default EMA/RSI strategy on task OHLCV bars and persist if DB configured."""
        async def _work() -> BacktestResult:
            result = run_strategy_backtest(
                BacktestRequest(
                    symbol=task.symbol,
                    timeframe=task.timeframe,
                    bars=task.bars,
                    stop_loss_pct=task.stop_loss_pct,
                    correlation_id=correlation_id,
                )
            )
            if self.shared_core is not None and self.shared_core.has_persistence:
                await self.shared_core.save_backtest_result(result)
            return result

        return await self.execute_tracked(
            correlation_id=correlation_id,
            action="backtest_strategy",
            data_sources=["shared_core.market_ohlcv"],
            fn=_work,
            summary_fn=lambda b: f"strategy={b.strategy_name}, sharpe={b.annualized_sharpe}, passed={b.passed_validation}",
        )

    async def compare_strategies(
        self,
        symbol: str,
        timeframe: str,
        bars: list[OHLCVBar],
        param_grid: list[tuple[int, int]] | None = None,
        stop_loss_pct: float | None = 0.03,
        correlation_id: str = "strategy-compare",
    ) -> dict[str, Any]:
        """Run and rank multiple strategy parameterizations on historical OHLCV bars."""
        grid = param_grid or [(5, 13), (8, 21), (12, 26)]
        results: list[BacktestResult] = []
        for fast_span, slow_span in grid:
            res = run_strategy_backtest(
                BacktestRequest(
                    symbol=symbol,
                    timeframe=timeframe,
                    bars=bars,
                    fast_span=fast_span,
                    slow_span=slow_span,
                    stop_loss_pct=stop_loss_pct,
                    correlation_id=correlation_id,
                )
            )
            results.append(res)
            if self.shared_core is not None and self.shared_core.has_persistence:
                await self.shared_core.save_backtest_result(res)

        ranked = sorted(
            results,
            key=lambda r: (r.passed_validation, r.annualized_sharpe, r.total_return_pct),
            reverse=True,
        )
        return {
            "symbol": symbol,
            "timeframe": timeframe,
            "strategies_tested": len(ranked),
            "best_strategy": ranked[0].strategy_name if ranked else None,
            "rankings": [
                {
                    "strategy_name": r.strategy_name,
                    "annualized_sharpe": r.annualized_sharpe,
                    "total_return_pct": r.total_return_pct,
                    "win_rate": r.win_rate,
                    "max_drawdown_pct": r.max_drawdown_pct,
                    "total_trades": r.total_trades,
                    "passed_validation": r.passed_validation,
                }
                for r in ranked
            ],
            "results": ranked,
        }

    async def compare_all_strategies(
        self,
        symbol: str,
        timeframe: str,
        bars: list[OHLCVBar],
        strategies: tuple[str, ...] = SUPPORTED_STRATEGIES,
        train_ratio: float = 0.60,
        stop_loss_pct: float | None = 0.03,
        correlation_id: str = "strategy-walk-forward",
    ) -> dict[str, Any]:
        """Run 60/40 walk-forward validation across EMA crossover, Donchian, and ATR trailing."""
        evaluated: list[dict[str, Any]] = []
        for strat in strategies:
            wf = run_walk_forward_validation(
                symbol=symbol,
                timeframe=timeframe,
                bars=bars,
                strategy_type=strat,
                train_ratio=train_ratio,
                stop_loss_pct=stop_loss_pct,
            )
            evaluated.append(wf)
            if self.shared_core is not None and self.shared_core.has_persistence:
                test_res = BacktestResult.model_validate(wf["test"])
                await self.shared_core.save_backtest_result(test_res)

        ranked = sorted(
            evaluated,
            key=lambda r: (
                not r["insufficient_sample"],
                r["annualized_sharpe"],
                r["profit_factor"],
                r["total_return_pct"],
            ),
            reverse=True,
        )
        return {
            "symbol": symbol,
            "timeframe": timeframe,
            "train_ratio": train_ratio,
            "strategies_tested": len(ranked),
            "best_strategy": ranked[0]["strategy_name"] if ranked else None,
            "rankings": ranked,
        }

    @staticmethod
    def apply_feedback_confidences(
        comparison: dict[str, Any],
        confidences: dict[str, dict[str, Any]],
    ) -> dict[str, Any]:
        """Attach feedback-driven confidence scores to ranked strategies."""
        for row in comparison.get("rankings", []):
            strat = row.get("strategy_name")
            if strat in confidences:
                row["feedback_confidence"] = confidences[strat]["confidence"]
                row["feedback_note"] = confidences[strat]["notes"]
            else:
                row["feedback_confidence"] = 0.70
                row["feedback_note"] = "No prior execution feedback."
        return comparison

    @staticmethod
    def load_lvtrade_backtest_results(path: str | Path) -> list[dict[str, Any]]:
        """Load and normalize existing LVTrade backtest harness results from JSON or CSV."""
        file_path = Path(path)
        if not file_path.is_file():
            raise FileNotFoundError(f"LVTrade backtest file not found: {file_path}")

        suffix = file_path.suffix.lower()
        if suffix == ".json":
            raw = json.loads(file_path.read_text(encoding="utf-8"))
            rows = raw if isinstance(raw, list) else raw.get("results", [raw])
        elif suffix == ".csv":
            with file_path.open("r", encoding="utf-8", newline="") as fh:
                rows = list(csv.DictReader(fh))
        else:
            raise ValueError(f"Unsupported backtest result format: {suffix}")

        normalized: list[dict[str, Any]] = []
        for row in rows:
            raw_win = row.get("win_rate")
            if raw_win is None and row.get("win_pct") is not None:
                raw_win = float(row["win_pct"]) / 100.0
            normalized.append(
                {
                    "strategy_name": str(row.get("strategy_name") or row.get("strategy") or "lvtrade_strategy"),
                    "total_trades": int(float(row.get("total_trades") or row.get("trades") or 0)),
                    "win_rate": round(float(raw_win or 0.0), 4),
                    "net_pnl": float(row.get("net_pnl") or 0.0),
                    "expectancy": float(row.get("expectancy") or row.get("net_exp_rs") or 0.0),
                    "profit_factor": float(row.get("profit_factor") or 0.0),
                    "total_return_pct": float(row.get("total_return_pct") or row.get("return_pct") or 0.0),
                    "annualized_sharpe": float(row.get("annualized_sharpe") or row.get("sharpe") or 0.0),
                    "max_drawdown_pct": float(row.get("max_drawdown_pct") or row.get("max_dd") or 0.0),
                    "max_dd_rs": float(row.get("max_dd_rs") or 0.0),
                    "robustness_flags": str(row.get("robustness_flags") or ""),
                }
            )
        return normalized


class RiskAgent(BaseAgent):
    """Risk & Trades group: assesses exposure, drawdown, and risk limits."""

    def __init__(self, health_monitor: HealthMonitor, audit_analyzer: LogAuditAnalyzer) -> None:
        super().__init__("RiskAgent", health_monitor, audit_analyzer)

    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> RiskSizingRecommendation:
        """Compute VaR, drawdown risk, and fractional Kelly position sizing."""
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


class TradeAnalysisAgent(BaseAgent):
    """Risk & Trades group: analyzes entries, exits, trade quality, and live LVTrade execution feedback."""

    def __init__(
        self,
        health_monitor: HealthMonitor,
        audit_analyzer: LogAuditAnalyzer,
        shared_core: SharedResearchCore,
    ) -> None:
        super().__init__("TradeAnalysisAgent", health_monitor, audit_analyzer)
        self.shared_core = shared_core

    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> dict[str, Any]:
        """Mine historical trade logs and merge live LVTrade execution feedback."""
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
