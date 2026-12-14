"""API cost tracking for Tavily search calls and OpenAI token usage."""

from __future__ import annotations

import csv
from datetime import datetime, timezone
from pathlib import Path
from typing import Any


class ApiCostTracker:
    """Track Tavily API calls and OpenAI token usage and append daily totals to CSV."""

    def __init__(
        self,
        csv_path: str | Path = Path("data/processed/api_costs.csv"),
        tavily_cost_per_call: float = 0.001,
        openai_input_cost_per_1k: float = 0.00015,
        openai_output_cost_per_1k: float = 0.0006,
    ) -> None:
        self.csv_path = Path(csv_path)
        self.tavily_cost_per_call = tavily_cost_per_call
        self.openai_input_cost_per_1k = openai_input_cost_per_1k
        self.openai_output_cost_per_1k = openai_output_cost_per_1k
        self.tavily_calls: int = 0
        self.openai_calls: int = 0
        self.openai_prompt_tokens: int = 0
        self.openai_completion_tokens: int = 0

    def record_tavily(self, calls: int = 1) -> None:
        """Record one or more Tavily search API calls."""
        if calls > 0:
            self.tavily_calls += calls

    def record_openai(
        self,
        prompt_tokens: int = 0,
        completion_tokens: int = 0,
        total_tokens: int | None = None,
    ) -> None:
        """Record an OpenAI API call and its token usage."""
        self.openai_calls += 1
        if prompt_tokens == 0 and completion_tokens == 0 and total_tokens:
            self.openai_prompt_tokens += total_tokens
        else:
            self.openai_prompt_tokens += max(0, prompt_tokens)
            self.openai_completion_tokens += max(0, completion_tokens)

    @property
    def openai_tokens(self) -> int:
        """Total OpenAI tokens consumed in this run."""
        return self.openai_prompt_tokens + self.openai_completion_tokens

    @property
    def estimated_cost(self) -> float:
        """Estimated USD cost for Tavily calls and OpenAI gpt-4o-mini tokens."""
        tavily_cost = self.tavily_calls * self.tavily_cost_per_call
        openai_cost = (
            (self.openai_prompt_tokens / 1000.0) * self.openai_input_cost_per_1k
            + (self.openai_completion_tokens / 1000.0) * self.openai_output_cost_per_1k
        )
        return round(tavily_cost + openai_cost, 6)

    def summary(self) -> dict[str, Any]:
        """Return a JSON-serializable cost summary."""
        return {
            "tavily_calls": self.tavily_calls,
            "openai_calls": self.openai_calls,
            "openai_tokens": self.openai_tokens,
            "estimated_cost": self.estimated_cost,
        }

    def flush_daily(self, report_date: str | None = None) -> Path:
        """Append today's API cost summary row to data/processed/api_costs.csv."""
        resolved_date = report_date or datetime.now(timezone.utc).strftime("%Y-%m-%d")
        self.csv_path.parent.mkdir(parents=True, exist_ok=True)
        write_header = not self.csv_path.is_file() or self.csv_path.stat().st_size == 0

        with self.csv_path.open("a", encoding="utf-8", newline="") as fh:
            writer = csv.DictWriter(
                fh,
                fieldnames=["date", "tavily_calls", "openai_tokens", "estimated_cost"],
            )
            if write_header:
                writer.writeheader()
            writer.writerow(
                {
                    "date": resolved_date,
                    "tavily_calls": self.tavily_calls,
                    "openai_tokens": self.openai_tokens,
                    "estimated_cost": f"{self.estimated_cost:.6f}",
                }
            )
        return self.csv_path
