"""API cost tracker for OpenAI (gpt-4o-mini), Tavily (1000/mo free), and Angel One headroom."""

from __future__ import annotations

import json
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

USD_TO_INR = 84.0
OPENAI_INPUT_PER_1M_USD = 0.15
OPENAI_OUTPUT_PER_1M_USD = 0.60
TAVILY_FREE_MONTHLY_LIMIT = 1000
TAVILY_OVERAGE_PER_CALL_USD = 0.008


class MonitoringCostTracker:
    """Tracks daily and monthly API usage & INR costs with budget alerts (> ₹50/day, > ₹500/mo)."""

    def __init__(
        self,
        store_path: str | Path = Path("data/metrics/api_costs.json"),
        daily_alert_inr: float = 50.0,
        monthly_alert_inr: float = 500.0,
    ) -> None:
        self.store_path = Path(store_path)
        self.daily_alert_inr = daily_alert_inr
        self.monthly_alert_inr = monthly_alert_inr
        self._data: dict[str, dict[str, Any]] = self._load()

    def _load(self) -> dict[str, dict[str, Any]]:
        if self.store_path.is_file():
            try:
                return json.loads(self.store_path.read_text(encoding="utf-8"))
            except Exception:
                return {}
        return {}

    def _save(self) -> None:
        self.store_path.parent.mkdir(parents=True, exist_ok=True)
        self.store_path.write_text(json.dumps(self._data, indent=2), encoding="utf-8")

    def _day_bucket(self, date_str: str) -> dict[str, Any]:
        if date_str not in self._data:
            self._data[date_str] = {
                "openai_input_tokens": 0,
                "openai_output_tokens": 0,
                "tavily_searches": 0,
                "angel_calls": 0,
            }
        return self._data[date_str]

    def record_openai(self, input_tokens: int, output_tokens: int, target_date: str | None = None) -> None:
        d = target_date or datetime.now(UTC).date().isoformat()
        bucket = self._day_bucket(d)
        bucket["openai_input_tokens"] += max(0, input_tokens)
        bucket["openai_output_tokens"] += max(0, output_tokens)
        self._save()

    def record_tavily(self, searches: int = 1, target_date: str | None = None) -> None:
        d = target_date or datetime.now(UTC).date().isoformat()
        bucket = self._day_bucket(d)
        bucket["tavily_searches"] += max(0, searches)
        self._save()

    def record_angel(self, calls: int = 1, target_date: str | None = None) -> None:
        d = target_date or datetime.now(UTC).date().isoformat()
        bucket = self._day_bucket(d)
        bucket["angel_calls"] += max(0, calls)
        self._save()

    @staticmethod
    def _compute_openai_inr(in_tok: int, out_tok: int) -> float:
        usd = (in_tok / 1_000_000.0) * OPENAI_INPUT_PER_1M_USD + (
            out_tok / 1_000_000.0
        ) * OPENAI_OUTPUT_PER_1M_USD
        return usd * USD_TO_INR

    def get_daily_summary(self, target_date: str | None = None) -> dict[str, Any]:
        d = target_date or datetime.now(UTC).date().isoformat()
        b = self._day_bucket(d)
        openai_inr = self._compute_openai_inr(b["openai_input_tokens"], b["openai_output_tokens"])
        month_prefix = d[:7]
        monthly_tavily = sum(
            v["tavily_searches"] for k, v in self._data.items() if k.startswith(month_prefix)
        )
        tavily_inr = (
            b["tavily_searches"] * TAVILY_OVERAGE_PER_CALL_USD * USD_TO_INR
            if monthly_tavily > TAVILY_FREE_MONTHLY_LIMIT
            else 0.0
        )
        total_inr = round(openai_inr + tavily_inr, 4)
        return {
            "date": d,
            "openai_input_tokens": b["openai_input_tokens"],
            "openai_output_tokens": b["openai_output_tokens"],
            "tavily_searches": b["tavily_searches"],
            "angel_calls": b["angel_calls"],
            "angel_rate_limit_headroom_per_min": max(0, 60 - min(60, b["angel_calls"])),
            "cost_inr": total_inr,
            "daily_alert": total_inr > self.daily_alert_inr,
        }

    def get_monthly_summary(self, month_prefix: str | None = None) -> dict[str, Any]:
        m = month_prefix or datetime.now(UTC).strftime("%Y-%m")
        days = {k: v for k, v in self._data.items() if k.startswith(m)}
        in_tok = sum(v["openai_input_tokens"] for v in days.values())
        out_tok = sum(v["openai_output_tokens"] for v in days.values())
        tavily_total = sum(v["tavily_searches"] for v in days.values())
        angel_total = sum(v["angel_calls"] for v in days.values())

        openai_inr = self._compute_openai_inr(in_tok, out_tok)
        overage = max(0, tavily_total - TAVILY_FREE_MONTHLY_LIMIT)
        tavily_inr = overage * TAVILY_OVERAGE_PER_CALL_USD * USD_TO_INR
        total_inr = round(openai_inr + tavily_inr, 4)

        return {
            "month": m,
            "openai_input_tokens": in_tok,
            "openai_output_tokens": out_tok,
            "tavily_searches": tavily_total,
            "tavily_free_remaining": max(0, TAVILY_FREE_MONTHLY_LIMIT - tavily_total),
            "angel_calls": angel_total,
            "cost_inr": total_inr,
            "monthly_alert": total_inr > self.monthly_alert_inr,
        }

    def summary(self, target_date: str | None = None) -> dict[str, Any]:
        daily = self.get_daily_summary(target_date=target_date)
        monthly = self.get_monthly_summary(month_prefix=daily["date"][:7])
        alerts: list[str] = []
        if daily["daily_alert"]:
            alerts.append(f"Daily cost ₹{daily['cost_inr']:.2f} exceeded ₹{self.daily_alert_inr:.2f}")
        if monthly["monthly_alert"]:
            alerts.append(f"Monthly cost ₹{monthly['cost_inr']:.2f} exceeded ₹{self.monthly_alert_inr:.2f}")
        return {"daily": daily, "monthly": monthly, "alerts": alerts}
