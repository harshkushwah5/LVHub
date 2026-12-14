"""Shared Research Core managing live quality status, execution feedback, and async SQLite persistence."""

from __future__ import annotations

import asyncio
import json
import sqlite3
from collections import deque
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from src.monitoring.health_monitor import HealthMonitor
from src.schemas.contracts import NewsItem, OHLCVBar
from src.schemas.multi_agent import (
    AgentHealthStatus,
    BacktestResult,
    ExecutionFeedbackRecord,
    ExecutionFeedbackSummary,
    SharedCoreQualityStatus,
)


class SharedResearchCore:
    """Central data, quality status, async SQLite store, and execution-feedback store."""

    def __init__(
        self,
        health_monitor: HealthMonitor,
        max_feedback_records: int = 500,
        db_path: str | Path | None = None,
    ) -> None:
        self.health_monitor = health_monitor
        self._feedback: deque[ExecutionFeedbackRecord] = deque(maxlen=max_feedback_records)
        self._latest_quality: SharedCoreQualityStatus | None = None
        self.db_path: Path | None = Path(db_path) if db_path is not None else None
        self._db_initialized: bool = False

    def _connect_sync(self) -> sqlite3.Connection:
        if self.db_path is None:
            raise RuntimeError("SharedResearchCore db_path is not configured.")
        self.db_path.parent.mkdir(parents=True, exist_ok=True)
        conn = sqlite3.connect(str(self.db_path), timeout=10.0)
        conn.row_factory = sqlite3.Row
        return conn

    def _ensure_schema_sync(self) -> None:
        if self.db_path is None or self._db_initialized:
            return
        with self._connect_sync() as conn:
            conn.executescript(
                """
                PRAGMA journal_mode=WAL;
                CREATE TABLE IF NOT EXISTS research_results (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    task_id TEXT NOT NULL,
                    correlation_id TEXT NOT NULL,
                    symbol TEXT NOT NULL,
                    result_type TEXT NOT NULL,
                    payload_json TEXT NOT NULL,
                    created_at TEXT NOT NULL
                );
                CREATE TABLE IF NOT EXISTS historical_trade_stats (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    source_db TEXT NOT NULL,
                    strategy_id TEXT NOT NULL,
                    total_trades INTEGER NOT NULL,
                    win_rate REAL NOT NULL,
                    avg_pnl REAL NOT NULL,
                    total_pnl REAL NOT NULL,
                    best_trade_pnl REAL NOT NULL,
                    worst_trade_pnl REAL NOT NULL,
                    stats_json TEXT NOT NULL,
                    created_at TEXT NOT NULL
                );
                CREATE TABLE IF NOT EXISTS backtest_results (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    symbol TEXT NOT NULL,
                    timeframe TEXT NOT NULL,
                    strategy_name TEXT NOT NULL,
                    total_trades INTEGER NOT NULL,
                    win_rate REAL NOT NULL,
                    total_return_pct REAL NOT NULL,
                    annualized_sharpe REAL NOT NULL,
                    max_drawdown_pct REAL NOT NULL,
                    passed_validation INTEGER NOT NULL,
                    payload_json TEXT NOT NULL,
                    created_at TEXT NOT NULL
                );
                CREATE TABLE IF NOT EXISTS execution_feedback (
                    feedback_id TEXT PRIMARY KEY,
                    recommendation_id TEXT,
                    symbol TEXT NOT NULL,
                    order_status TEXT NOT NULL,
                    requested_qty REAL NOT NULL,
                    filled_qty REAL NOT NULL,
                    expected_price REAL NOT NULL,
                    executed_price REAL,
                    slippage_bps REAL NOT NULL,
                    realized_pnl REAL NOT NULL,
                    reject_reason TEXT,
                    executed_at TEXT NOT NULL
                );
                """
            )
        self._db_initialized = True

    async def initialize_db(self) -> None:
        """Initialize the LVHub SQLite schema asynchronously."""
        if self.db_path is None:
            return
        await asyncio.to_thread(self._ensure_schema_sync)

    async def save_research_result(
        self,
        task_id: str,
        correlation_id: str,
        symbol: str,
        result_type: str,
        payload: dict[str, Any],
    ) -> int:
        """Persist a research artifact payload to LVHub's SQLite database."""
        if self.db_path is None:
            return -1

        def _insert() -> int:
            self._ensure_schema_sync()
            now = datetime.now(timezone.utc).isoformat()
            with self._connect_sync() as conn:
                cur = conn.execute(
                    """
                    INSERT INTO research_results
                        (task_id, correlation_id, symbol, result_type, payload_json, created_at)
                    VALUES (?, ?, ?, ?, ?, ?)
                    """,
                    (task_id, correlation_id, symbol.upper(), result_type, json.dumps(payload), now),
                )
                return int(cur.lastrowid or 0)

        return await asyncio.to_thread(_insert)

    async def list_research_results(
        self,
        symbol: str | None = None,
        result_type: str | None = None,
        limit: int = 50,
    ) -> list[dict[str, Any]]:
        """Query persisted research results from LVHub's SQLite database."""
        if self.db_path is None:
            return []

        def _query() -> list[dict[str, Any]]:
            self._ensure_schema_sync()
            clauses: list[str] = []
            params: list[Any] = []
            if symbol:
                clauses.append("symbol = ?")
                params.append(symbol.upper())
            if result_type:
                clauses.append("result_type = ?")
                params.append(result_type)
            where_sql = f"WHERE {' AND '.join(clauses)}" if clauses else ""
            params.append(limit)
            with self._connect_sync() as conn:
                rows = conn.execute(
                    f"""
                    SELECT id, task_id, correlation_id, symbol, result_type, payload_json, created_at
                    FROM research_results
                    {where_sql}
                    ORDER BY id DESC
                    LIMIT ?
                    """,
                    params,
                ).fetchall()
            return [
                {
                    "id": row["id"],
                    "task_id": row["task_id"],
                    "correlation_id": row["correlation_id"],
                    "symbol": row["symbol"],
                    "result_type": row["result_type"],
                    "payload": json.loads(row["payload_json"]),
                    "created_at": row["created_at"],
                }
                for row in rows
            ]

        return await asyncio.to_thread(_query)

    async def save_historical_stats(
        self,
        source_db: str,
        strategy_id: str,
        stats: dict[str, Any],
    ) -> int:
        """Persist aggregated historical trade statistics to LVHub's SQLite database."""
        if self.db_path is None:
            return -1

        def _insert() -> int:
            self._ensure_schema_sync()
            now = datetime.now(timezone.utc).isoformat()
            with self._connect_sync() as conn:
                cur = conn.execute(
                    """
                    INSERT INTO historical_trade_stats
                        (source_db, strategy_id, total_trades, win_rate, avg_pnl,
                         total_pnl, best_trade_pnl, worst_trade_pnl, stats_json, created_at)
                    VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                    """,
                    (
                        source_db,
                        strategy_id,
                        int(stats.get("total_trades", 0)),
                        float(stats.get("win_rate", 0.0)),
                        float(stats.get("avg_pnl", 0.0)),
                        float(stats.get("total_pnl", 0.0)),
                        float(stats.get("best_trade_pnl", 0.0)),
                        float(stats.get("worst_trade_pnl", 0.0)),
                        json.dumps(stats),
                        now,
                    ),
                )
                return int(cur.lastrowid or 0)

        return await asyncio.to_thread(_insert)

    async def save_backtest_result(self, result: BacktestResult) -> int:
        """Persist a BacktestResult to LVHub's SQLite database."""
        if self.db_path is None:
            return -1

        def _insert() -> int:
            self._ensure_schema_sync()
            now = datetime.now(timezone.utc).isoformat()
            with self._connect_sync() as conn:
                cur = conn.execute(
                    """
                    INSERT INTO backtest_results
                        (symbol, timeframe, strategy_name, total_trades, win_rate,
                         total_return_pct, annualized_sharpe, max_drawdown_pct,
                         passed_validation, payload_json, created_at)
                    VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                    """,
                    (
                        result.symbol.upper(),
                        result.timeframe,
                        result.strategy_name,
                        result.total_trades,
                        result.win_rate,
                        result.total_return_pct,
                        result.annualized_sharpe,
                        result.max_drawdown_pct,
                        int(result.passed_validation),
                        result.model_dump_json(),
                        now,
                    ),
                )
                return int(cur.lastrowid or 0)

        return await asyncio.to_thread(_insert)

    async def list_backtest_results(
        self,
        symbol: str | None = None,
        limit: int = 50,
    ) -> list[BacktestResult]:
        """Load persisted BacktestResult records from LVHub's SQLite database."""
        if self.db_path is None:
            return []

        def _query() -> list[BacktestResult]:
            self._ensure_schema_sync()
            with self._connect_sync() as conn:
                if symbol:
                    rows = conn.execute(
                        "SELECT payload_json FROM backtest_results WHERE symbol = ? ORDER BY id DESC LIMIT ?",
                        (symbol.upper(), limit),
                    ).fetchall()
                else:
                    rows = conn.execute(
                        "SELECT payload_json FROM backtest_results ORDER BY id DESC LIMIT ?",
                        (limit,),
                    ).fetchall()
            return [BacktestResult.model_validate_json(r["payload_json"]) for r in rows]

        return await asyncio.to_thread(_query)

    def record_execution_feedback(self, record: ExecutionFeedbackRecord) -> ExecutionFeedbackSummary:
        """Store execution feedback (fills, slippage, realized P&L, rejects) from LVTrade."""
        self._feedback.append(record)
        if self.db_path is not None:
            self._ensure_schema_sync()
            with self._connect_sync() as conn:
                conn.execute(
                    """
                    INSERT OR REPLACE INTO execution_feedback
                        (feedback_id, recommendation_id, symbol, order_status, requested_qty,
                         filled_qty, expected_price, executed_price, slippage_bps,
                         realized_pnl, reject_reason, executed_at)
                    VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                    """,
                    (
                        record.feedback_id,
                        record.recommendation_id,
                        record.symbol.upper(),
                        record.order_status,
                        record.requested_qty,
                        record.filled_qty,
                        record.expected_price,
                        record.executed_price,
                        record.slippage_bps,
                        record.realized_pnl,
                        record.reject_reason,
                        record.executed_at.isoformat(),
                    ),
                )
        return self.feedback_summary(symbol=record.symbol)

    async def record_execution_feedback_async(
        self, record: ExecutionFeedbackRecord
    ) -> ExecutionFeedbackSummary:
        """Async wrapper to store execution feedback in memory and SQLite."""
        return await asyncio.to_thread(self.record_execution_feedback, record)

    def feedback_summary(self, symbol: str | None = None, recent_limit: int = 10) -> ExecutionFeedbackSummary:
        """Aggregate stored execution feedback for agents (e.g. TradeAnalysis, Risk, StrategyTesting)."""
        records = [
            r for r in self._feedback
            if symbol is None or r.symbol.upper() == symbol.upper()
        ]
        if not records:
            return ExecutionFeedbackSummary(
                total_feedbacks=0,
                fill_rate=1.0,
                avg_slippage_bps=0.0,
                total_realized_pnl=0.0,
                reject_count=0,
                recent_records=[],
            )

        total = len(records)
        filled_or_partial = sum(1 for r in records if r.order_status in ("filled", "partial"))
        rejects = sum(1 for r in records if r.order_status == "rejected")
        avg_slip = sum(r.slippage_bps for r in records) / total
        total_pnl = sum(r.realized_pnl for r in records)

        return ExecutionFeedbackSummary(
            total_feedbacks=total,
            fill_rate=round(filled_or_partial / total, 4),
            avg_slippage_bps=round(avg_slip, 2),
            total_realized_pnl=round(total_pnl, 4),
            reject_count=rejects,
            recent_records=records[-recent_limit:],
        )

    def publish_quality_status(
        self,
        bars: list[OHLCVBar] | None = None,
        news_items: list[NewsItem] | None = None,
        reference_time: datetime | None = None,
    ) -> SharedCoreQualityStatus:
        """Evaluate freshness (<5 min), completeness, and source health for the Release Gate."""
        freshness_reports = self.health_monitor.evaluate_data_freshness(
            bars=bars,
            news_items=news_items,
            reference_time=reference_time,
        )
        health_snap = self.health_monitor.snapshot()

        freshness_ok = all(r.is_fresh for r in freshness_reports) if freshness_reports else False
        completeness_ok = all(not r.missing_data_detected for r in freshness_reports) if freshness_reports else False
        source_health_ok = health_snap.overall_status != AgentHealthStatus.UNHEALTHY

        blocking_reasons: list[str] = []
        if not freshness_ok:
            stale_sources = [r.source for r in freshness_reports if not r.is_fresh]
            blocking_reasons.append(f"Stale data (>5 min) in sources: {', '.join(stale_sources) or 'none'}")
        if not completeness_ok:
            incomplete = [r.source for r in freshness_reports if r.missing_data_detected]
            blocking_reasons.append(f"Incomplete/missing data in sources: {', '.join(incomplete) or 'none'}")
        if not source_health_ok:
            blocking_reasons.append("One or more platform components reported unhealthy status.")

        status = SharedCoreQualityStatus(
            freshness_ok=freshness_ok,
            completeness_ok=completeness_ok,
            source_health_ok=source_health_ok,
            feedback_connected=len(self._feedback) > 0,
            passed=freshness_ok and completeness_ok and source_health_ok,
            blocking_reasons=blocking_reasons,
            data_freshness=freshness_reports,
        )
        self._latest_quality = status
        return status

    def latest_quality_status(self) -> SharedCoreQualityStatus | None:
        """Return most recently published live quality status."""
        return self._latest_quality
