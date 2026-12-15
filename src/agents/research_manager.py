"""Research Manager: sole owner of outbound recommendations with checkpointed, resumable tasks."""

from __future__ import annotations

import asyncio
from collections import deque
from typing import Any
from uuid import uuid4

from src.agents.base import TrackedComponent
from src.agents.leaf_agents import (
    HistoricalDataAgent,
    MarketTrendAgent,
    NewsSentimentAgent,
    RiskAgent,
    StrategyTestingAgent,
    TradeAnalysisAgent,
)
from src.agents.release_gate import ReleaseGate
from src.core.shared_core import SharedResearchCore
from src.data_ingestion.tavily_news import TavilyNewsClient
from src.messaging.event_bus import InMemoryEventBus
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor
from src.schemas.contracts import (
    ActionRecommendation,
    InsightEnvelope,
    MarketRegime,
    SentimentInsight,
    TrendSignal,
    utc_now,
)
from src.schemas.multi_agent import (
    BacktestResult,
    CombinedResearchSummary,
    ComponentRole,
    ResearchTaskRequest,
    SharedCoreQualityStatus,
    TaskCheckpointState,
    TestedRecommendation,
)

ALL_AGENT_KEYS = [
    "market_trend",
    "news_sentiment",
    "historical_data",
    "strategy_testing",
    "risk",
    "trade_analysis",
]


class ResearchManager(TrackedComponent):
    """Direct orchestrator of the 6 specialized agents; single output path via ReleaseGate."""

    def __init__(
        self,
        health_monitor: HealthMonitor,
        audit_analyzer: LogAuditAnalyzer,
        shared_core: SharedResearchCore,
        release_gate: ReleaseGate,
        event_bus: InMemoryEventBus,
        tavily_client: TavilyNewsClient | None = None,
        summary_topic: str = "research.summaries.v1",
        report_history_limit: int = 50,
    ) -> None:
        super().__init__("ResearchManager", ComponentRole.MANAGER, health_monitor, audit_analyzer)
        self.shared_core = shared_core
        self.release_gate = release_gate
        self.event_bus = event_bus
        self.summary_topic = summary_topic

        # Six specialized agents reporting directly to ResearchManager (coordinators removed)
        self.market_trend_agent = MarketTrendAgent(health_monitor, audit_analyzer)
        self.news_sentiment_agent = NewsSentimentAgent(
            health_monitor, audit_analyzer, tavily_client=tavily_client
        )
        self.historical_data_agent = HistoricalDataAgent(health_monitor, audit_analyzer, shared_core)
        self.strategy_testing_agent = StrategyTestingAgent(
            health_monitor, audit_analyzer, shared_core=shared_core
        )
        self.risk_agent = RiskAgent(health_monitor, audit_analyzer)
        self.trade_analysis_agent = TradeAnalysisAgent(health_monitor, audit_analyzer, shared_core)

        self._checkpoints: dict[str, TaskCheckpointState] = {}
        self._reports: deque[CombinedResearchSummary] = deque(maxlen=report_history_limit)

    def get_checkpoint(self, task_id: str) -> TaskCheckpointState | None:
        """Return checkpoint state for a task."""
        return self._checkpoints.get(task_id)

    def save_checkpoint(self, checkpoint: TaskCheckpointState) -> None:
        """Persist or update a task checkpoint."""
        self._checkpoints[checkpoint.task_id] = checkpoint

    def recent_reports(self, limit: int = 20) -> list[CombinedResearchSummary]:
        """Return recent CombinedResearchSummary reports for the User Portal."""
        items = list(self._reports)
        return items[-limit:]

    async def _run_single_agent(
        self,
        key: str,
        task: ResearchTaskRequest,
        correlation_id: str,
    ) -> tuple[str, Any]:
        if key == "market_trend":
            res = await self.market_trend_agent.run(task, correlation_id)
            return key, res.model_dump(mode="json")
        if key == "news_sentiment":
            res = await self.news_sentiment_agent.run(task, correlation_id)
            return key, res
        if key == "historical_data":
            res = await self.historical_data_agent.run(task, correlation_id)
            return key, res
        if key == "strategy_testing":
            res = await self.strategy_testing_agent.run(task, correlation_id)
            return key, res.model_dump(mode="json")
        if key == "risk":
            res = await self.risk_agent.run(task, correlation_id)
            return key, res.model_dump(mode="json")
        if key == "trade_analysis":
            res = await self.trade_analysis_agent.run(task, correlation_id)
            return key, res
        raise ValueError(f"Unknown agent key: {key}")

    async def _execute_from_checkpoint(self, checkpoint: TaskCheckpointState) -> CombinedResearchSummary:
        task = checkpoint.task_request
        correlation_id = checkpoint.correlation_id

        async def _orchestrate() -> CombinedResearchSummary:
            if checkpoint.pending_agents:
                pending_keys = list(checkpoint.pending_agents)
                results = await asyncio.gather(
                    *(self._run_single_agent(key, task, correlation_id) for key in pending_keys),
                    return_exceptions=True,
                )
                still_pending: list[str] = []
                for key, outcome in zip(pending_keys, results):
                    if isinstance(outcome, BaseException):
                        checkpoint.completed_agents[key] = {"error": str(outcome)}
                        still_pending.append(key)
                    else:
                        _, payload = outcome
                        checkpoint.completed_agents[key] = payload
                checkpoint.pending_agents = still_pending
                checkpoint.updated_at = utc_now()
                self._checkpoints[checkpoint.task_id] = checkpoint

            outputs = checkpoint.completed_agents
            trend_sig = TrendSignal.model_validate(outputs["market_trend"])
            sent_bundle = outputs["news_sentiment"]
            sent_insight = SentimentInsight.model_validate(sent_bundle["sentiment"])
            sent_warnings = list(sent_bundle.get("warnings", []))

            hist_out = outputs["historical_data"]
            quality_status = SharedCoreQualityStatus.model_validate(hist_out["quality_status"])
            backtest = BacktestResult.model_validate(outputs["strategy_testing"])
            risk_out = outputs["risk"]
            trade_bundle = outputs["trade_analysis"]
            trade_insight = trade_bundle["trade_insight"]
            fb_summary = trade_bundle["execution_feedback"]
            fb_warnings = list(trade_bundle.get("feedback_warnings", []))

            raw_action = trend_sig.action
            regime = trend_sig.regime
            risk_warnings = [*risk_out.get("risk_warnings", []), *fb_warnings]
            pos_frac = float(risk_out["recommended_position_fraction"])
            confidence = float(trend_sig.confidence)

            rationale = [
                f"Trend={trend_sig.direction.value} ({regime.value})",
                f"Sentiment={sent_insight.label.value} (score={sent_insight.score})",
                f"Backtest passed={backtest.passed_validation} (Sharpe={backtest.annualized_sharpe})",
            ]
            if fb_summary["total_feedbacks"] > 0:
                rationale.append(
                    f"Live LVTrade feedback: fill_rate={fb_summary['fill_rate']:.1%}, avg_slippage={fb_summary['avg_slippage_bps']}bps"
                )

            final_action = raw_action
            if raw_action == ActionRecommendation.BUY and not backtest.passed_validation:
                final_action = ActionRecommendation.HOLD
                pos_frac = min(pos_frac, 0.05)
                rationale.append("Downgraded BUY to HOLD because strategy backtest did not pass validation.")
            elif sent_insight.label.value == "negative" and raw_action == ActionRecommendation.BUY:
                final_action = ActionRecommendation.HOLD
                confidence = round(confidence * 0.75, 4)
                risk_warnings.append("BEARISH news sentiment detected; holding BUY pending confirmation.")
                rationale.append("Sentiment conflict detected; holding pending confirmation.")
            elif sent_insight.label.value == "negative":
                risk_warnings.append("BEARISH news sentiment detected; exercise caution on entries.")

            if regime == MarketRegime.HIGH_VOLATILITY and risk_warnings:
                final_action = ActionRecommendation.REDUCE_RISK
                pos_frac = min(pos_frac, 0.05)

            recommendation = TestedRecommendation(
                symbol=task.symbol,
                action=final_action,
                strategy_name=backtest.strategy_name,
                confidence=round(confidence, 4),
                recommended_position_fraction=round(pos_frac, 4),
                stop_loss_pct=task.stop_loss_pct,
                backtest_passed=backtest.passed_validation,
                risk_warnings=risk_warnings,
                rationale=rationale,
            )

            # Single output path: ResearchManager submits outbound recommendation ONLY to ReleaseGate
            gate_record = self.release_gate.submit(recommendation, quality_status)

            findings = [
                f"[Market Intelligence] Trend={trend_sig.direction.value} ({regime.value}), Sentiment={sent_insight.label.value} ({sent_insight.score:.2f}).",
                f"[Research & Testing] Curated {hist_out['bars_count']} bars; Backtest return={backtest.total_return_pct:.2%}, Sharpe={backtest.annualized_sharpe:.2f}.",
                f"[Risk & Trades] Pos fraction={pos_frac:.2%}, Trades mined={trade_insight['total_trades']}, Feedbacks={fb_summary['total_feedbacks']}.",
            ]
            all_risks = [*sent_warnings, *quality_status.blocking_reasons, *risk_warnings]
            if gate_record.research_only_fallback:
                all_risks.append(
                    "ReleaseGate blocked recommendation due to Data Quality failure (research-only)."
                )

            health_snap = self.health_monitor.snapshot()
            summary = CombinedResearchSummary(
                task_id=checkpoint.task_id,
                correlation_id=correlation_id,
                symbol=task.symbol,
                timeframe=task.timeframe,
                findings=findings,
                tests=backtest,
                risks=all_risks,
                recommendations=[recommendation],
                agent_reports=outputs,
                data_quality=quality_status,
                release_gate=gate_record,
                health_status=health_snap.overall_status,
            )
            return summary

        try:
            summary = await self.execute_tracked(
                correlation_id=correlation_id,
                action="orchestrate_direct_agents",
                data_sources=[
                    "shared_core.market_ohlcv",
                    "shared_core.news_items",
                    "shared_core.bot_trade_logs",
                    "shared_core.execution_feedback",
                ],
                fn=_orchestrate,
                summary_fn=lambda s: (
                    f"symbol={s.symbol}, action={s.recommendations[0].action.value}, gate={s.release_gate.human_approval_status.value}"
                ),
            )
            checkpoint.status = "completed"
            checkpoint.updated_at = utc_now()
            self._checkpoints[checkpoint.task_id] = checkpoint
            self._reports.append(summary)

            # Combined Research Summary -> User Portal (one source of truth)
            await self.event_bus.publish(
                self.summary_topic,
                InsightEnvelope(correlation_id=correlation_id, payload=summary),
            )
            return summary
        except Exception as exc:
            checkpoint.status = "failed"
            checkpoint.last_error = str(exc)
            checkpoint.updated_at = utc_now()
            self._checkpoints[checkpoint.task_id] = checkpoint
            raise

    async def run_research_cycle(self, task: ResearchTaskRequest) -> CombinedResearchSummary:
        """Start a new checkpointed research cycle across all 6 agents."""
        task_id = str(uuid4())
        correlation_id = task.correlation_id or str(uuid4())
        checkpoint = TaskCheckpointState(
            task_id=task_id,
            correlation_id=correlation_id,
            symbol=task.symbol,
            status="running",
            completed_agents={},
            pending_agents=list(ALL_AGENT_KEYS),
            task_request=task,
        )
        self._checkpoints[task_id] = checkpoint
        return await self._execute_from_checkpoint(checkpoint)

    async def resume_task(self, task_id: str) -> CombinedResearchSummary:
        """Resume a checkpointed task, executing only remaining pending agents."""
        checkpoint = self._checkpoints.get(task_id)
        if checkpoint is None:
            raise KeyError(f"Task checkpoint not found: {task_id}")
        checkpoint.status = "running"
        checkpoint.last_error = None
        return await self._execute_from_checkpoint(checkpoint)
