"""AI synthesis engine combining TrendReport, SentimentReport, and Feedback into DailyBrief."""

from __future__ import annotations

import json
from typing import Any

from src.core.cost_tracker import ApiCostTracker
from src.core.logging import get_logger
from src.data_ingestion.openai_summarizer import OpenAINotConfiguredError, OpenAISummarizer
from src.schemas.sentiment import SentimentReport
from src.schemas.trend import TrendReport

logger = get_logger("lvhub.synthesizer")


def template_synthesize(
    trend: TrendReport,
    sentiment: SentimentReport,
    feedback: dict[str, Any],
) -> tuple[str, list[str]]:
    """Deterministic template-based synthesis fallback when OpenAI is unavailable."""
    net_pnl = float(feedback.get("net_pnl", 0.0))
    total_trades = int(feedback.get("total_trades", 0))
    synthesis = (
        f"{trend.symbol} trend is {trend.trend} (confidence {trend.confidence}/100, "
        f"RSI14={trend.rsi14:.1f}, ADX14={trend.adx14:.1f}). "
        f"News sentiment is {sentiment.overall_sentiment} (score={sentiment.overall_score:+.2f}, "
        f"vs yesterday={sentiment.vs_yesterday}). "
        f"Recent 30d paper feedback: {total_trades} trades, net P&L={net_pnl:.2f}."
    )

    recs: list[str] = []
    if trend.trend == "BULLISH" and sentiment.overall_sentiment != "NEGATIVE":
        recs.append(f"Favor long-biased setups on {trend.symbol} with ATR14={trend.atr14:.2f} stop sizing.")
    elif trend.trend == "BEARISH" and sentiment.overall_sentiment != "POSITIVE":
        recs.append(f"Stay defensive or favor short/hedged setups on {trend.symbol} while trend is BEARISH.")
    else:
        recs.append(f"Keep position sizes reduced on {trend.symbol} due to mixed/sideways signals.")

    if total_trades > 0 and net_pnl < 0:
        recs.append("Tighten entry filters and review recent losing trades before increasing size.")
    else:
        recs.append("Maintain standard paper risk limits and monitor intraday slippage.")

    return synthesis, recs


class DailyBriefSynthesizer:
    """Uses OpenAI gpt-4o-mini to synthesize trend, sentiment, and feedback with template fallback."""

    def __init__(
        self,
        summarizer: OpenAISummarizer | None = None,
        cost_tracker: ApiCostTracker | None = None,
    ) -> None:
        self.summarizer = summarizer
        self.cost_tracker = cost_tracker

    async def synthesize(
        self,
        trend: TrendReport,
        sentiment: SentimentReport,
        feedback: dict[str, Any],
    ) -> tuple[str, list[str], str]:
        """Return (synthesis_text, recommendations_list, method_used)."""
        if self.summarizer is None:
            syn, recs = template_synthesize(trend, sentiment, feedback)
            return syn, recs, "template_fallback"

        trend_brief = (
            f"{trend.symbol} {trend.trend} (conf={trend.confidence}, RSI={trend.rsi14}, ADX={trend.adx14})"
        )
        sent_brief = (
            f"{sentiment.overall_sentiment} (score={sentiment.overall_score:+.2f}, {sentiment.vs_yesterday})"
        )
        fb_brief = (
            f"trades={feedback.get('total_trades', 0)}, "
            f"net_pnl={feedback.get('net_pnl', 0.0)}, "
            f"win_loss_ratio={feedback.get('win_loss_ratio', 0.0)}"
        )
        system_prompt = (
            "Respond strictly as JSON with keys: "
            '"synthesis" (a concise 3-line market synthesis string) and '
            '"recommendations" (list of 2-3 short actionable strings for a paper trading bot).'
        )
        user_prompt = (
            f"Given market trend: {trend_brief}, news sentiment: {sent_brief}, "
            f"recent performance: {fb_brief}, provide a 3-line market synthesis and "
            "2-3 actionable recommendations for a paper trading bot."
        )
        try:
            raw = await self.summarizer.summarize_text(
                system_prompt=system_prompt,
                user_prompt=user_prompt,
                max_tokens=260,
                cost_tracker=self.cost_tracker,
            )
            cleaned = raw.strip().removeprefix("```json").removeprefix("```").removesuffix("```").strip()
            parsed = json.loads(cleaned)
            synthesis = str(parsed.get("synthesis") or "").strip()
            recs = [str(r).strip() for r in (parsed.get("recommendations") or []) if str(r).strip()]
            if synthesis and recs:
                return synthesis, recs[:3], "openai_gpt4o_mini"
        except (OpenAINotConfiguredError, Exception) as exc:
            logger.warning("AI synthesis failed/unconfigured (%s); using template fallback.", exc)

        syn, recs = template_synthesize(trend, sentiment, feedback)
        return syn, recs, "template_fallback"
