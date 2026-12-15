"""Performance tracker computing hit rate, slippage, latency, 30d accuracy, and strategy confidence."""

from __future__ import annotations

import json
import math
from collections import defaultdict
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

from src.core.shared_core import SharedResearchCore
from src.data_ingestion.storage import load_market_data
from src.feedback.trade_reader import TradeReader


def _parse_iso(raw: Any) -> datetime | None:
    if not raw:
        return None
    try:
        dt = datetime.fromisoformat(str(raw).replace("Z", "+00:00"))
        return dt if dt.tzinfo else dt.replace(tzinfo=UTC)
    except ValueError:
        return None


class PerformanceTracker:
    """Computes recommendation accuracy, slippage, latency, 30d summary, and strategy confidence."""

    def __init__(
        self,
        shared_core: SharedResearchCore,
        high_slippage_bps: float = 25.0,
    ) -> None:
        self.shared_core = shared_core
        self.high_slippage_bps = high_slippage_bps

    def compute_metrics(
        self,
        feedback_rows: list[dict[str, Any]],
        total_recommendations: int | None = None,
        now: datetime | None = None,
    ) -> dict[str, Any]:
        """Compute hit rate, avg slippage, latency, rolling 30-day accuracy, and P&L attribution."""
        ref_now = now or datetime.now(UTC)
        cutoff_30d = ref_now - timedelta(days=30)

        executed = [r for r in feedback_rows if r.get("status", "executed") == "executed"]
        made = total_recommendations if total_recommendations is not None else len(feedback_rows)

        if not executed:
            return {
                "recommendations_made": made,
                "recommendations_executed": 0,
                "hit_rate": 0.0,
                "avg_slippage": 0.0,
                "avg_slippage_bps": 0.0,
                "avg_latency_seconds": 0.0,
                "rolling_30d_hit_rate": 0.0,
                "rolling_30d_count": 0,
                "lvhub_attributed_pnl": 0.0,
                "high_slippage_symbols": [],
            }

        wins = sum(1 for r in executed if float(r.get("actual_pnl", 0.0)) > 0)
        avg_slip = sum(float(r.get("slippage", 0.0)) for r in executed) / len(executed)
        avg_slip_bps = sum(float(r.get("slippage_bps", 0.0)) for r in executed) / len(executed)
        avg_latency = sum(float(r.get("latency_seconds", 0.0)) for r in executed) / len(executed)
        total_pnl = sum(float(r.get("actual_pnl", 0.0)) for r in executed)

        rolling_rows = [
            r
            for r in executed
            if (_parse_iso(r.get("executed_at")) or ref_now) >= cutoff_30d
        ]
        rolling_wins = sum(1 for r in rolling_rows if float(r.get("actual_pnl", 0.0)) > 0)
        rolling_hit = rolling_wins / len(rolling_rows) if rolling_rows else 0.0

        sym_slip: dict[str, list[float]] = defaultdict(list)
        for r in executed:
            sym_slip[str(r.get("symbol", "")).upper()].append(abs(float(r.get("slippage_bps", 0.0))))
        high_slip_syms = sorted(
            sym
            for sym, vals in sym_slip.items()
            if vals and (sum(vals) / len(vals)) > self.high_slippage_bps
        )

        return {
            "recommendations_made": made,
            "recommendations_executed": len(executed),
            "hit_rate": round(wins / len(executed), 4),
            "avg_slippage": round(avg_slip, 4),
            "avg_slippage_bps": round(avg_slip_bps, 2),
            "avg_latency_seconds": round(avg_latency, 2),
            "rolling_30d_hit_rate": round(rolling_hit, 4),
            "rolling_30d_count": len(rolling_rows),
            "lvhub_attributed_pnl": round(total_pnl, 4),
            "high_slippage_symbols": high_slip_syms,
        }

    @staticmethod
    def compute_strategy_confidence(
        feedback_rows: list[dict[str, Any]],
        base_confidence: float = 0.70,
    ) -> dict[str, dict[str, Any]]:
        """Adjust strategy confidence scores based on realized hit rate and slippage."""
        grouped: dict[str, list[dict[str, Any]]] = defaultdict(list)
        for row in feedback_rows:
            grouped[str(row.get("strategy_name") or "default")].append(row)

        confidences: dict[str, dict[str, Any]] = {}
        for strat, rows in sorted(grouped.items()):
            wins = sum(1 for r in rows if float(r.get("actual_pnl", 0.0)) > 0)
            hit_rate = wins / len(rows)
            avg_slip = sum(float(r.get("slippage", 0.0)) for r in rows) / len(rows)

            if hit_rate < 0.45:
                conf = max(0.20, round(base_confidence - 0.25, 4))
                note = f"Lowered confidence due to low hit rate ({hit_rate:.1%})."
            elif hit_rate >= 0.60:
                conf = min(0.95, round(base_confidence + 0.15, 4))
                note = f"Boosted confidence due to strong hit rate ({hit_rate:.1%})."
            else:
                conf = round(base_confidence, 4)
                note = f"Neutral confidence at {hit_rate:.1%} hit rate."

            confidences[strat] = {
                "strategy_name": strat,
                "confidence": conf,
                "hit_rate": round(hit_rate, 4),
                "avg_slippage": round(avg_slip, 4),
                "sample_size": len(rows),
                "notes": note,
            }
        return confidences

    async def update_strategy_confidences(
        self,
        feedback_rows: list[dict[str, Any]],
        base_confidence: float = 0.70,
    ) -> dict[str, dict[str, Any]]:
        """Compute and persist per-strategy confidence scores in LVHub's database."""
        confidences = self.compute_strategy_confidence(feedback_rows, base_confidence=base_confidence)
        if self.shared_core.has_persistence:
            for strat, info in confidences.items():
                await self.shared_core.save_strategy_confidence(
                    strategy_name=strat,
                    confidence=info["confidence"],
                    hit_rate=info["hit_rate"],
                    avg_slippage=info["avg_slippage"],
                    sample_size=info["sample_size"],
                    notes=info["notes"],
                )
        return confidences

    def get_performance_summary(
        self,
        days: int = 30,
        trades: list[dict[str, Any]] | None = None,
        trade_reader: TradeReader | None = None,
        output_dir: str | Path | None = Path("data/feedback"),
        report_date: str | None = None,
    ) -> dict[str, Any]:
        """Compute 30-day trade summary and persist performance_{date}.json."""
        rows = (
            list(trades)
            if trades is not None
            else (trade_reader.get_recent_trades(days=days) if trade_reader is not None else [])
        )
        closed = [r for r in rows if str(r.get("status", "")).lower() not in ("open", "active")]

        if not closed:
            summary: dict[str, Any] = {
                "days": days,
                "total_trades": 0,
                "wins": 0,
                "losses": 0,
                "win_loss_ratio": 0.0,
                "gross_pnl": 0.0,
                "net_pnl": 0.0,
                "best_trade": 0.0,
                "worst_trade": 0.0,
                "avg_holding_minutes": 0.0,
                "strategy_breakdown": {},
            }
        else:
            pnls = [float(r.get("net_pnl", r.get("actual_pnl", 0.0))) for r in closed]
            gross_total = sum(float(r.get("gross_pnl", r.get("net_pnl", 0.0))) for r in closed)
            wins = sum(1 for p in pnls if p > 0)
            losses = sum(1 for p in pnls if p < 0)
            win_loss_ratio = round(wins / losses, 4) if losses > 0 else (float(wins) if wins > 0 else 0.0)

            hold_mins: list[float] = []
            by_strat: dict[str, list[float]] = defaultdict(list)
            for r, p in zip(closed, pnls):
                by_strat[str(r.get("strategy_name") or "default")].append(p)
                t_in = _parse_iso(r.get("entry_time"))
                t_out = _parse_iso(r.get("exit_time"))
                if t_in is not None and t_out is not None and t_out >= t_in:
                    hold_mins.append((t_out - t_in).total_seconds() / 60.0)

            strat_breakdown = {
                strat: {
                    "trades": len(vals),
                    "win_rate": round(sum(1 for v in vals if v > 0) / len(vals), 4),
                    "net_pnl": round(sum(vals), 4),
                }
                for strat, vals in sorted(by_strat.items())
            }
            summary = {
                "days": days,
                "total_trades": len(closed),
                "wins": wins,
                "losses": losses,
                "win_loss_ratio": win_loss_ratio,
                "gross_pnl": round(gross_total, 4),
                "net_pnl": round(sum(pnls), 4),
                "best_trade": round(max(pnls), 4),
                "worst_trade": round(min(pnls), 4),
                "avg_holding_minutes": round(sum(hold_mins) / len(hold_mins), 2) if hold_mins else 0.0,
                "strategy_breakdown": strat_breakdown,
            }

        if output_dir is not None:
            date_str = report_date or datetime.now(UTC).date().isoformat()
            out_dir = Path(output_dir)
            out_dir.mkdir(parents=True, exist_ok=True)
            out_path = out_dir / f"performance_{date_str}.json"
            out_path.write_text(json.dumps(summary, indent=2), encoding="utf-8")
            summary["output_path"] = str(out_path)
        return summary

    @staticmethod
    def get_recommendation_accuracy(
        trends_dir: str | Path = Path("data/processed/trends"),
        sentiment_dir: str | Path = Path("data/processed/sentiment"),
        market_dir: str | Path = Path("data/raw/market"),
        symbol: str = "NIFTY",
    ) -> dict[str, Any]:
        """Measure trend-direction match rate and sentiment correlation with next-day returns."""
        t_dir = Path(trends_dir)
        s_dir = Path(sentiment_dir)
        m_dir = Path(market_dir)

        trend_matches = 0
        trend_total = 0
        sent_scores: list[float] = []
        next_returns: list[float] = []

        # Build date -> close map from market CSVs
        close_by_date: dict[str, float] = {}
        if m_dir.is_dir():
            dates = sorted(p.name for p in m_dir.iterdir() if p.is_dir())
            if dates:
                df = load_market_data(symbol, (dates[0], dates[-1]), base_dir=m_dir)
                for _, row in df.iterrows():
                    d_key = str(row["timestamp"])[:10]
                    close_by_date[d_key] = float(row["close"])

        sorted_market_dates = sorted(close_by_date.keys())
        next_day_return: dict[str, float] = {}
        for idx in range(len(sorted_market_dates) - 1):
            d0, d1 = sorted_market_dates[idx], sorted_market_dates[idx + 1]
            c0, c1 = close_by_date[d0], close_by_date[d1]
            if c0 > 0:
                next_day_return[d0] = (c1 - c0) / c0

        if t_dir.is_dir():
            for tf in sorted(t_dir.glob("*.json")):
                d_str = tf.stem
                if d_str not in next_day_return:
                    continue
                try:
                    raw = json.loads(tf.read_text(encoding="utf-8"))
                    rep = raw.get("reports", {}).get(symbol.upper())
                    if not rep:
                        continue
                    trend_lbl = str(rep.get("trend", "SIDEWAYS")).upper()
                    ret = next_day_return[d_str]
                    if trend_lbl in ("BULLISH", "BEARISH"):
                        trend_total += 1
                        if (trend_lbl == "BULLISH" and ret > 0) or (trend_lbl == "BEARISH" and ret < 0):
                            trend_matches += 1
                except Exception:
                    continue

        if s_dir.is_dir():
            for sf in sorted(s_dir.glob("*.json")):
                d_str = sf.stem
                if d_str not in next_day_return:
                    continue
                try:
                    raw = json.loads(sf.read_text(encoding="utf-8"))
                    score = float(raw.get("report", raw).get("overall_score", 0.0))
                    sent_scores.append(score)
                    next_returns.append(next_day_return[d_str])
                except Exception:
                    continue

        corr = 0.0
        if len(sent_scores) >= 2:
            mx = sum(sent_scores) / len(sent_scores)
            my = sum(next_returns) / len(next_returns)
            num = sum((x - mx) * (y - my) for x, y in zip(sent_scores, next_returns))
            den_x = math.sqrt(sum((x - mx) ** 2 for x in sent_scores))
            den_y = math.sqrt(sum((y - my) ** 2 for y in next_returns))
            if den_x > 1e-12 and den_y > 1e-12:
                corr = round(num / (den_x * den_y), 4)

        return {
            "symbol": symbol.upper(),
            "trend_predictions_evaluated": trend_total,
            "trend_direction_accuracy": round(trend_matches / trend_total, 4) if trend_total > 0 else 0.0,
            "sentiment_samples": len(sent_scores),
            "sentiment_return_correlation": corr,
        }
