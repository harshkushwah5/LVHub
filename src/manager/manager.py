"""Research Manager module (Blueprint v2 ResearchManager + Day 12 ResearchManagerV2)."""

from __future__ import annotations

import json
import time
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from src.agents.market_trend.agent import MarketTrendAgentV2
from src.agents.news_sentiment.agent import NewsSentimentAgentV2
from src.agents.research_manager import ALL_AGENT_KEYS, ResearchManager
from src.core.config import Settings, get_settings
from src.core.cost_tracker import ApiCostTracker
from src.core.database import SharedResearchCore
from src.core.logging import get_logger
from src.core.logging_config import set_request_id
from src.core.pipeline_state import PipelineStateMachine, PipelineStatus
from src.data_ingestion.daily_pipeline import run_daily_pipeline
from src.data_ingestion.openai_summarizer import OpenAISummarizer
from src.data_ingestion.storage import is_data_fresh
from src.feedback.ingester import FeedbackIngester
from src.feedback.tracker import PerformanceTracker
from src.feedback.trade_reader import TradeReader
from src.gate.release_gate import ReleaseGateV2
from src.integrations.tavily_client import TavilyNewsClient
from src.integrations.telegram_client import TelegramBotClient
from src.manager.synthesizer import DailyBriefSynthesizer
from src.monitoring.health_monitor import HealthMonitor
from src.schemas.daily_brief import DailyBrief
from src.schemas.sentiment import SentimentReport
from src.schemas.trend import TrendReport

logger = get_logger("lvhub.research_manager_v2")


def _fallback_trend(symbol: str, date_str: str, reason: str) -> TrendReport:
    return TrendReport(
        symbol=symbol,
        date=date_str,
        trend="SIDEWAYS",
        confidence=0,
        ema20=0.0,
        ema50=0.0,
        rsi14=50.0,
        atr14=0.0,
        adx14=0.0,
        macd_histogram=0.0,
        reasoning=f"Fallback due to trend agent failure: {reason}",
        sector_rotation=None,
    )


def _fallback_sentiment(date_str: str, reason: str) -> SentimentReport:
    return SentimentReport(
        date=date_str,
        overall_sentiment="NEUTRAL",
        overall_score=0.0,
        article_count=0,
        top_bullish=[],
        top_bearish=[],
        sector_sentiment={},
        vs_yesterday="STABLE",
        reasoning=f"Fallback due to sentiment agent failure: {reason}",
    )


class ResearchManagerV2:
    """Orchestrates Data Pipeline -> Trend -> Sentiment -> Feedback -> Synthesizer -> ReleaseGateV2."""

    def __init__(
        self,
        settings: Settings | None = None,
        trend_agent: MarketTrendAgentV2 | None = None,
        sentiment_agent: NewsSentimentAgentV2 | None = None,
        feedback_ingester: FeedbackIngester | None = None,
        performance_tracker: PerformanceTracker | None = None,
        synthesizer: DailyBriefSynthesizer | None = None,
        release_gate: ReleaseGateV2 | None = None,
        pipeline_fn: Any | None = None,
    ) -> None:
        self.cfg = settings or get_settings()
        self.cost_tracker = ApiCostTracker(csv_path=self.cfg.processed_data_dir / "api_costs.csv")
        self.core = SharedResearchCore(
            health_monitor=HealthMonitor(),
            db_path=None if self.cfg.database_url else self.cfg.lvhub_db_path,
            database_url=self.cfg.database_url,
        )
        self.summarizer = OpenAISummarizer(
            api_key=self.cfg.openai_api_key,
            model=self.cfg.openai_model,
            timeout_seconds=self.cfg.openai_timeout_seconds,
        )
        self.tavily = TavilyNewsClient(
            api_key=self.cfg.tavily_api_key,
            base_url=self.cfg.tavily_base_url,
            timeout_seconds=self.cfg.tavily_timeout_seconds,
            cache_ttl_seconds=self.cfg.tavily_cache_ttl_seconds,
        )
        self.trend_agent = trend_agent or MarketTrendAgentV2(
            raw_market_dir=Path(self.cfg.data_dir) / "raw" / "market",
            processed_trends_dir=self.cfg.processed_data_dir / "trends",
        )
        self.sentiment_agent = sentiment_agent or NewsSentimentAgentV2(
            tavily_client=self.tavily,
            openai_summarizer=self.summarizer,
            raw_news_dir=Path(self.cfg.data_dir) / "raw" / "news",
            processed_sentiment_dir=self.cfg.processed_data_dir / "sentiment",
            cost_tracker=self.cost_tracker,
        )
        self.feedback_ingester = feedback_ingester or FeedbackIngester(
            shared_core=self.core,
            lvtrade_db_path=self.cfg.lvtrade_db_path,
            feedback_db_path=self.cfg.feedback_db_path,
        )
        self.performance_tracker = performance_tracker or PerformanceTracker(self.core)
        self.synthesizer = synthesizer or DailyBriefSynthesizer(
            summarizer=self.summarizer,
            cost_tracker=self.cost_tracker,
        )
        self.release_gate = release_gate or ReleaseGateV2(
            raw_market_dir=Path(self.cfg.data_dir) / "raw" / "market",
            gate_state_dir=self.cfg.processed_data_dir / "gate",
        )
        self._pipeline_fn = pipeline_fn or run_daily_pipeline
        self.state_machine = PipelineStateMachine(
            state_path=Path(self.cfg.data_dir) / "pipeline_state.json",
            lock_path=Path(self.cfg.data_dir) / "pipeline.lock",
        )
        self.telegram_client: TelegramBotClient | None = (
            TelegramBotClient(self.cfg.telegram_bot_token, self.cfg.telegram_chat_id)
            if self.cfg.telegram_bot_token and self.cfg.telegram_chat_id
            else None
        )

    async def _send_degradation_alert(self, warnings: list[str], date_str: str) -> None:
        if not warnings or self.telegram_client is None:
            return
        try:
            body = "\n".join(f"- {w}" for w in warnings[:6])
            await self.telegram_client.send_alert(
                title=f"LVHub Degradation ({date_str})",
                body=body,
                level="WARNING",
            )
        except Exception as exc:
            logger.warning("Failed sending degradation Telegram alert: %s", exc)

    async def run_daily_research(
        self,
        symbol: str = "NIFTY",
        target_date: str | None = None,
        data_is_fresh_override: bool | None = None,
        resume: bool = False,
    ) -> dict[str, Any]:
        """Run the full 6-step research pipeline with state machine, degradation, and timings."""
        date_str = target_date or datetime.now(UTC).date().isoformat()
        state_snap = self.state_machine.start_run(run_date=date_str, resume=resume)
        set_request_id(str(state_snap.get("run_id") or date_str))

        timings_ms: dict[str, float] = {}
        warnings: list[str] = []
        critical_failures: list[str] = []
        pipeline_res: dict[str, Any] = {}

        try:
            # 1. Daily Data Pipeline
            t0 = time.perf_counter()
            if self.state_machine.is_step_completed("data_pipeline"):
                pipeline_res = self.state_machine.get_step_output("data_pipeline") or {}
            else:
                try:
                    pipeline_res = await self._pipeline_fn(settings=self.cfg, target_date=date_str)
                    for err in pipeline_res.get("errors") or []:
                        warnings.append(f"pipeline: {err}")
                    self.state_machine.mark_step_completed("data_pipeline", pipeline_res)
                except Exception as exc:
                    logger.error("Data pipeline failed: %s", exc)
                    if is_data_fresh(
                        symbol, max_age_minutes=24 * 60, base_dir=Path(self.cfg.data_dir) / "raw" / "market"
                    ):
                        warnings.append(
                            f"Angel/pipeline unavailable ({exc}); using cached market data marked STALE."
                        )
                    else:
                        warnings.append(f"pipeline failed: {exc}")
            timings_ms["data_pipeline"] = round((time.perf_counter() - t0) * 1000.0, 2)

            # 2. Market Trend Agent
            t0 = time.perf_counter()
            if self.state_machine.is_step_completed("trend_agent"):
                trend_report = TrendReport(**self.state_machine.get_step_output("trend_agent"))
            else:
                try:
                    trend_report = self.trend_agent.run_for_symbol(symbol=symbol, target_date=date_str)
                    self.trend_agent.processed_trends_dir.mkdir(parents=True, exist_ok=True)
                    trend_out = self.trend_agent.processed_trends_dir / f"{date_str}.json"
                    trend_out.write_text(
                        json.dumps(
                            {"date": date_str, "reports": {symbol.upper(): trend_report.to_dict()}}, indent=2
                        ),
                        encoding="utf-8",
                    )
                    self.state_machine.mark_step_completed("trend_agent", trend_report.to_dict())
                except Exception as exc:
                    logger.error("MarketTrendAgentV2 failed: %s", exc)
                    critical_failures.append(f"trend_agent: {exc}")
                    warnings.append(f"trend_agent failed: {exc}")
                    trend_report = _fallback_trend(symbol, date_str, str(exc))
            timings_ms["trend_agent"] = round((time.perf_counter() - t0) * 1000.0, 2)

            # 3. News Sentiment Agent
            t0 = time.perf_counter()
            if self.state_machine.is_step_completed("sentiment_agent"):
                sentiment_report = SentimentReport(**self.state_machine.get_step_output("sentiment_agent"))
            else:
                try:
                    sent_out = await self.sentiment_agent.run(target_date=date_str)
                    rep_dict = sent_out.get("report", sent_out)
                    sentiment_report = SentimentReport(**rep_dict)
                    if any(
                        a.get("scoring_method") == "keyword_fallback" for a in sent_out.get("articles", [])
                    ):
                        warnings.append("OpenAI scorer unavailable; using keyword FALLBACK.")
                    self.state_machine.mark_step_completed("sentiment_agent", sentiment_report.to_dict())
                except Exception as exc:
                    logger.error("NewsSentimentAgentV2 failed: %s", exc)
                    warnings.append(f"sentiment_agent failed - sentiment unavailable ({exc})")
                    sentiment_report = _fallback_sentiment(date_str, f"sentiment unavailable: {exc}")
            timings_ms["sentiment_agent"] = round((time.perf_counter() - t0) * 1000.0, 2)

            # 4. Feedback Ingester & Performance Tracker
            t0 = time.perf_counter()
            feedback_summary: dict[str, Any] = {"total_trades": 0, "net_pnl": 0.0}
            if self.state_machine.is_step_completed("feedback"):
                feedback_summary = self.state_machine.get_step_output("feedback") or feedback_summary
            else:
                try:
                    await self.feedback_ingester.ingest_daily_feedback(target_date=date_str)
                    reader = TradeReader(self.cfg.lvtrade_db_path)
                    feedback_summary = self.performance_tracker.get_performance_summary(
                        days=30,
                        trade_reader=reader,
                        output_dir=self.cfg.feedback_db_path.parent,
                        report_date=date_str,
                    )
                    self.state_machine.mark_step_completed("feedback", feedback_summary)
                except Exception as exc:
                    logger.error("Feedback step failed: %s", exc)
                    warnings.append(f"feedback unavailable ({exc})")
                    feedback_summary = {"status": "feedback unavailable", "total_trades": 0, "net_pnl": 0.0}
            timings_ms["feedback"] = round((time.perf_counter() - t0) * 1000.0, 2)

            # 5. AI Synthesis
            t0 = time.perf_counter()
            synthesis_text, recs, syn_method = await self.synthesizer.synthesize(
                trend_report, sentiment_report, feedback_summary
            )
            if syn_method == "template_fallback":
                warnings.append("Synthesis used template FALLBACK.")
            timings_ms["synthesis"] = round((time.perf_counter() - t0) * 1000.0, 2)

            if trend_report.confidence == 0:
                overall_conf = 0
            else:
                sent_bonus = (
                    10
                    if (
                        (trend_report.trend == "BULLISH" and sentiment_report.overall_sentiment == "POSITIVE")
                        or (
                            trend_report.trend == "BEARISH"
                            and sentiment_report.overall_sentiment == "NEGATIVE"
                        )
                    )
                    else 0
                )
                overall_conf = min(100, max(0, trend_report.confidence + sent_bonus))

            brief = DailyBrief(
                date=date_str,
                trend=trend_report,
                sentiment=sentiment_report,
                feedback=feedback_summary,
                synthesis=synthesis_text,
                recommendations=recs,
                confidence=overall_conf,
                warnings=warnings,
            )

            briefs_dir = self.cfg.processed_data_dir / "briefs"
            briefs_dir.mkdir(parents=True, exist_ok=True)
            brief_path = briefs_dir / f"{date_str}.json"
            brief_payload = {**brief.to_dict(), "timings_ms": timings_ms}
            brief_path.write_text(json.dumps(brief_payload, indent=2), encoding="utf-8")
            (briefs_dir / "latest.json").write_text(json.dumps(brief_payload, indent=2), encoding="utf-8")

            # 6. Release Gate v2
            t0 = time.perf_counter()
            gate_result = self.release_gate.evaluate(
                brief,
                critical_failures=critical_failures,
                data_is_fresh=data_is_fresh_override,
            )
            timings_ms["release_gate"] = round((time.perf_counter() - t0) * 1000.0, 2)

            await self._send_degradation_alert(warnings, date_str)
            final_status = (
                PipelineStatus.FAILED
                if critical_failures
                else (PipelineStatus.PARTIAL if warnings else PipelineStatus.COMPLETED)
            )
            self.state_machine.finish_run(status=final_status, errors=warnings)

            logger.info(
                "ResearchManagerV2 completed %s: gate1=%s, gate2=%s, timings_ms=%s",
                date_str,
                gate_result["gate1_passed"],
                gate_result["gate2_status"],
                timings_ms,
            )
            return {
                "brief": brief,
                "gate_result": gate_result,
                "timings_ms": timings_ms,
                "brief_path": str(brief_path),
                "pipeline_status": pipeline_res.get("status", "skipped"),
            }
        except Exception as exc:
            self.state_machine.finish_run(status=PipelineStatus.FAILED, errors=[str(exc)])
            raise


__all__ = ["ALL_AGENT_KEYS", "ResearchManager", "ResearchManagerV2"]
