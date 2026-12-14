"""Daily Research Report generator saving Markdown summaries to data/processed/reports/."""

from __future__ import annotations

from datetime import datetime, timezone
from pathlib import Path
from typing import Any


def render_daily_report_markdown(
    report_date: str,
    symbol: str,
    tavily_news: list[dict[str, Any]] | None = None,
    historical_stats: dict[str, Any] | None = None,
    strategy_comparison: dict[str, Any] | None = None,
    release_gate_records: list[dict[str, Any]] | None = None,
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
    )
    out_path.write_text(content, encoding="utf-8")
    return out_path
