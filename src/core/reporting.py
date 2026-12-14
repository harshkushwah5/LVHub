"""Daily Research Report generator saving Markdown summaries to data/processed/reports/."""

from __future__ import annotations

import csv
from datetime import datetime, timezone
from pathlib import Path
from typing import Any


def ascii_equity_curve(values: list[float], width: int = 24) -> str:
    """Render a compact ASCII sparkline for an equity curve."""
    if not values:
        return "-"
    blocks = " .:-=+*#%@"
    if len(values) > width:
        step = len(values) / width
        sampled = [values[int(i * step)] for i in range(width)]
    else:
        sampled = list(values)
    lo, hi = min(sampled), max(sampled)
    span = hi - lo
    if span <= 1e-9:
        return "=" * len(sampled)
    return "".join(
        blocks[min(len(blocks) - 1, max(0, int(((v - lo) / span) * (len(blocks) - 1))))]
        for v in sampled
    )


def load_lvtrade_fii_dii(
    csv_path: str | Path = Path("D:/harsh/Trade tool/data/fii_dii_history.csv"),
    limit: int = 6,
) -> list[dict[str, Any]]:
    """Read recent FII/DII net flow rows from LVTrade's CSV file in read-only mode."""
    path = Path(csv_path)
    if not path.is_file():
        return []
    with path.open("r", encoding="utf-8", newline="") as fh:
        rows = list(csv.DictReader(fh))
    recent = rows[-limit:] if limit > 0 else rows
    return [
        {
            "date": row.get("date", ""),
            "category": row.get("category", ""),
            "netvalue": float(row.get("netvalue") or 0.0),
            "buyvalue": float(row.get("buyvalue") or 0.0),
            "sellvalue": float(row.get("sellvalue") or 0.0),
        }
        for row in reversed(recent)
    ]


def render_daily_report_markdown(
    report_date: str,
    symbol: str,
    tavily_news: list[dict[str, Any]] | None = None,
    historical_stats: dict[str, Any] | None = None,
    strategy_comparison: dict[str, Any] | None = None,
    release_gate_records: list[dict[str, Any]] | None = None,
    market_context: dict[str, Any] | None = None,
    execution_feedback: dict[str, Any] | None = None,
) -> str:
    """Render a structured Markdown daily research report."""
    lines: list[str] = [
        f"# LVHub Daily Research Report — {report_date}",
        "",
        f"- **Generated At (UTC)**: {datetime.now(timezone.utc).isoformat()}",
        f"- **Primary Symbol**: `{symbol}`",
        "",
        "## 1. Market Summary (Tavily News)",
    ]

    if tavily_news:
        for idx, item in enumerate(tavily_news[:3], start=1):
            title = item.get("title", "Untitled")
            source = item.get("source", "tavily")
            summary = str(item.get("body") or item.get("summary") or "").strip()
            lines.append(f"{idx}. **{title}** (*{source}*)")
            if summary:
                lines.append(f"   - {summary[:280]}")
    else:
        lines.append("- No live Tavily news fetched (TAVILY_API_KEY not configured or skipped).")

    lines.extend(["", "## 2. Historical Stats Snapshot (LVTrade)"])
    if historical_stats:
        lines.extend(
            [
                f"- **Total Trades**: {historical_stats.get('total_trades', 0)}",
                f"- **Win Rate**: {float(historical_stats.get('win_rate', 0.0)):.2%}",
                f"- **Average P&L**: {float(historical_stats.get('avg_pnl', 0.0)):.2f}",
                f"- **Total P&L**: {float(historical_stats.get('total_pnl', 0.0)):.2f}",
                f"- **Max Drawdown**: {float(historical_stats.get('max_drawdown', 0.0)):.2f}",
                f"- **Profit Factor**: {float(historical_stats.get('profit_factor', 0.0)):.2f}",
            ]
        )
        by_strat = historical_stats.get("by_strategy") or {}
        if by_strat:
            lines.extend(["", "| Strategy | Trades | Win Rate | Avg P&L | Total P&L |", "|---|---:|---:|---:|---:|"])
            for strat_name, s in by_strat.items():
                lines.append(
                    f"| {strat_name} | {s.get('total_trades', 0)} | {float(s.get('win_rate', 0.0)):.1%} "
                    f"| {float(s.get('avg_pnl', 0.0)):.2f} | {float(s.get('total_pnl', 0.0)):.2f} |"
                )
    else:
        lines.append("- No historical trade stats available.")

    lines.extend(["", "## 3. Strategy Performance Comparison"])
    rankings = (strategy_comparison or {}).get("rankings") or []
    if rankings:
        lines.extend(
            [
                f"- **Best Strategy**: `{(strategy_comparison or {}).get('best_strategy')}`",
                "",
                "| Strategy | Sharpe | Return % | Win Rate | Max DD % | Trades | Validated |",
                "|---|---:|---:|---:|---:|---:|---|",
            ]
        )
        for r in rankings:
            lines.append(
                f"| {r.get('strategy_name')} | {float(r.get('annualized_sharpe', 0.0)):.2f} "
                f"| {float(r.get('total_return_pct', 0.0)):.2%} | {float(r.get('win_rate', 0.0)):.1%} "
                f"| {float(r.get('max_drawdown_pct', 0.0)):.2%} | {r.get('total_trades', 0)} "
                f"| {'PASS' if r.get('passed_validation') else 'FAIL'} |"
            )
    else:
        lines.append("- No strategy comparison results recorded.")

    lines.extend(["", "## 4. Release Gate Recommendations"])
    if release_gate_records:
        for rec_wrap in release_gate_records:
            rec = rec_wrap.get("recommendation", rec_wrap)
            lines.append(
                f"- **{rec.get('symbol', symbol)}** | Action: `{rec.get('action')}` | "
                f"Strategy: `{rec.get('strategy_name')}` | Confidence: {float(rec.get('confidence', 0.0)):.2f} | "
                f"Gate Status: `{rec_wrap.get('human_approval_status', 'unknown')}`"
            )
            reasons = rec_wrap.get("data_quality_reasons") or []
            if reasons:
                lines.append(f"  - Blocking reasons: {'; '.join(reasons)}")
    else:
        lines.append("- No Release Gate recommendations generated.")

    lines.extend(["", "## 5. Market Context"])
    if market_context:
        lines.extend(
            [
                f"- **Overall Sentiment**: `{market_context.get('overall_label', 'NEUTRAL')}` "
                f"(score={float(market_context.get('overall_score', 0.0)):+.2f})",
                f"- **Sector Outlook**: {market_context.get('sector_outlook', 'Neutral / mixed')}",
            ]
        )
        articles = market_context.get("articles") or []
        if articles:
            lines.append("- **Key Headlines**:")
            for art in articles[:5]:
                lines.append(
                    f"  - [{art.get('sentiment', 'NEUTRAL')} | {float(art.get('score', 0.0)):+.2f}] "
                    f"{art.get('headline', '')}"
                )
        fii_dii = market_context.get("fii_dii") or []
        if fii_dii:
            lines.extend(["", "| Date | Category | Net Value (Cr) |", "|---|---|---:|"])
            for row in fii_dii[:6]:
                lines.append(
                    f"| {row.get('date')} | {row.get('category')} | {float(row.get('netvalue', 0.0)):,.2f} |"
                )
    else:
        lines.append("- No market context available.")

    lines.extend(["", "## 6. Execution Feedback"])
    if execution_feedback:
        metrics = execution_feedback.get("metrics") or execution_feedback
        lines.extend(
            [
                f"- **Recommendations Made vs Executed**: {metrics.get('recommendations_made', 0)} / {metrics.get('recommendations_executed', 0)}",
                f"- **Hit Rate**: {float(metrics.get('hit_rate', 0.0)):.1%} (30d rolling: {float(metrics.get('rolling_30d_hit_rate', 0.0)):.1%})",
                f"- **P&L Attribution (LVHub)**: {float(metrics.get('lvhub_attributed_pnl', 0.0)):.2f}",
                f"- **Average Slippage**: {float(metrics.get('avg_slippage_bps', 0.0)):.2f} bps (avg price diff={float(metrics.get('avg_slippage', 0.0)):.4f})",
                f"- **Average Execution Latency**: {float(metrics.get('avg_latency_seconds', 0.0)):.2f}s",
            ]
        )
        high_slip = metrics.get("high_slippage_symbols") or []
        if high_slip:
            lines.append(f"- **High Slippage Alert**: {', '.join(high_slip)}")
        conf_changes = execution_feedback.get("strategy_confidences") or {}
        if conf_changes:
            lines.append("- **Confidence Score Updates**:")
            for strat, info in conf_changes.items():
                lines.append(
                    f"  - `{strat}`: confidence={float(info.get('confidence', 0.7)):.2f} "
                    f"(hit_rate={float(info.get('hit_rate', 0.0)):.1%}) — {info.get('notes', '')}"
                )
    else:
        lines.append("- No execution feedback recorded yet.")

    lines.append("")
    return "\n".join(lines)


def generate_daily_report(
    symbol: str,
    output_dir: str | Path = Path("data/processed/reports"),
    report_date: str | None = None,
    tavily_news: list[dict[str, Any]] | None = None,
    historical_stats: dict[str, Any] | None = None,
    strategy_comparison: dict[str, Any] | None = None,
    release_gate_records: list[dict[str, Any]] | None = None,
    market_context: dict[str, Any] | None = None,
    execution_feedback: dict[str, Any] | None = None,
) -> Path:
    """Generate and save a Markdown daily research report to data/processed/reports/YYYY-MM-DD.md."""
    resolved_date = report_date or datetime.now(timezone.utc).strftime("%Y-%m-%d")
    out_dir = Path(output_dir)
    out_dir.mkdir(parents=True, exist_ok=True)
    out_path = out_dir / f"{resolved_date}.md"

    content = render_daily_report_markdown(
        report_date=resolved_date,
        symbol=symbol,
        tavily_news=tavily_news,
        historical_stats=historical_stats,
        strategy_comparison=strategy_comparison,
        release_gate_records=release_gate_records,
        market_context=market_context,
        execution_feedback=execution_feedback,
    )
    out_path.write_text(content, encoding="utf-8")
    return out_path


def generate_strategy_comparison_report(
    symbol: str,
    comparison: dict[str, Any],
    output_dir: str | Path = Path("data/processed/reports"),
    report_date: str | None = None,
) -> tuple[Path, Path]:
    """Generate Markdown and CSV strategy comparison reports with ASCII equity curves."""
    resolved_date = report_date or datetime.now(timezone.utc).strftime("%Y-%m-%d")
    out_dir = Path(output_dir)
    out_dir.mkdir(parents=True, exist_ok=True)
    md_path = out_dir / f"strategy_comparison_{resolved_date}.md"
    csv_path = out_dir / f"strategy_comparison_{resolved_date}.csv"

    rankings: list[dict[str, Any]] = list(comparison.get("rankings") or [])
    if rankings:
        best_sharpe = max(rankings, key=lambda r: float(r.get("annualized_sharpe", 0.0)))["strategy_name"]
        best_pf = max(rankings, key=lambda r: float(r.get("profit_factor", 0.0)))["strategy_name"]
        best_win = max(rankings, key=lambda r: float(r.get("win_rate", 0.0)))["strategy_name"]
        best_exp = max(rankings, key=lambda r: float(r.get("expectancy", 0.0)))["strategy_name"]
        lowest_dd = min(rankings, key=lambda r: float(r.get("max_drawdown_pct", 1.0)))["strategy_name"]
    else:
        best_sharpe = best_pf = best_win = best_exp = lowest_dd = "N/A"

    md_lines: list[str] = [
        f"# Strategy Comparison Report — {symbol} ({resolved_date})",
        "",
        f"- **Walk-Forward Split**: {int(float(comparison.get('train_ratio', 0.6)) * 100)}% Train / {int((1 - float(comparison.get('train_ratio', 0.6))) * 100)}% Test",
        f"- **Top Risk-Adjusted Strategy**: `{comparison.get('best_strategy', 'N/A')}`",
        "",
        "## Best Performer Per Metric",
        f"- **Best Sharpe**: `{best_sharpe}`",
        f"- **Best Profit Factor**: `{best_pf}`",
        f"- **Best Win Rate**: `{best_win}`",
        f"- **Best Expectancy**: `{best_exp}`",
        f"- **Lowest Max Drawdown**: `{lowest_dd}`",
        "",
        "## Comparison Table",
        "| Strategy | Trades | Sample Flag | Sharpe | Profit Factor | Win Rate | Expectancy | Max DD % | Equity Curve |",
        "|---|---:|---|---:|---:|---:|---:|---:|---|",
    ]

    csv_rows: list[dict[str, Any]] = []
    for r in rankings:
        trades = int(r.get("total_trades", 0))
        insufficient = bool(r.get("insufficient_sample", trades < 30))
        flag = "LOW_SAMPLE (<30)" if insufficient else "OK"
        curve = ascii_equity_curve(r.get("equity_curve") or [])
        md_lines.append(
            f"| {r.get('strategy_name')} | {trades} | {flag} "
            f"| {float(r.get('annualized_sharpe', 0.0)):.2f} "
            f"| {float(r.get('profit_factor', 0.0)):.2f} "
            f"| {float(r.get('win_rate', 0.0)):.1%} "
            f"| {float(r.get('expectancy', 0.0)):.2f} "
            f"| {float(r.get('max_drawdown_pct', 0.0)):.2%} "
            f"| `{curve}` |"
        )
        csv_rows.append(
            {
                "strategy_name": r.get("strategy_name"),
                "total_trades": trades,
                "insufficient_sample": insufficient,
                "annualized_sharpe": r.get("annualized_sharpe", 0.0),
                "profit_factor": r.get("profit_factor", 0.0),
                "win_rate": r.get("win_rate", 0.0),
                "expectancy": r.get("expectancy", 0.0),
                "max_drawdown_pct": r.get("max_drawdown_pct", 0.0),
                "total_return_pct": r.get("total_return_pct", 0.0),
            }
        )

    md_lines.append("")
    md_path.write_text("\n".join(md_lines), encoding="utf-8")

    fieldnames = [
        "strategy_name",
        "total_trades",
        "insufficient_sample",
        "annualized_sharpe",
        "profit_factor",
        "win_rate",
        "expectancy",
        "max_drawdown_pct",
        "total_return_pct",
    ]
    with csv_path.open("w", encoding="utf-8", newline="") as fh:
        writer = csv.DictWriter(fh, fieldnames=fieldnames)
        writer.writeheader()
        writer.writerows(csv_rows)

    return md_path, csv_path
