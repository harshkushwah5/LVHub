"""Market Trend Agent v2 using real stored OHLCV data and trend analyzer."""

from __future__ import annotations

import json
from datetime import UTC, date, datetime, timedelta
from pathlib import Path
from typing import Any

from src.agents.market_trend.analyzer import analyze_sector_rotation, analyze_trend
from src.core.logging import get_logger
from src.schemas.trend import TrendReport

logger = get_logger("lvhub.market_trend_v2")


class MarketTrendAgentV2:
    """Real-data Market Trend Agent producing TrendReport JSONs and tracking daily trend shifts."""

    def __init__(
        self,
        raw_market_dir: str | Path = Path("data/raw/market"),
        processed_trends_dir: str | Path = Path("data/processed/trends"),
    ) -> None:
        self.raw_market_dir = Path(raw_market_dir)
        self.processed_trends_dir = Path(processed_trends_dir)

    def _load_previous_trends(self, current_date: str) -> dict[str, str]:
        cur = date.fromisoformat(current_date[:10])
        for offset in range(1, 8):
            prev_path = self.processed_trends_dir / f"{(cur - timedelta(days=offset)).isoformat()}.json"
            if prev_path.is_file():
                try:
                    raw = json.loads(prev_path.read_text(encoding="utf-8"))
                    reports = raw.get("reports", {})
                    return {sym: str(rep.get("trend", "")) for sym, rep in reports.items()}
                except Exception:
                    return {}
        return {}

    def run_for_symbol(
        self,
        symbol: str = "NIFTY",
        target_date: str | None = None,
        include_sector_rotation: bool = True,
    ) -> TrendReport:
        """Analyze a single symbol and optionally attach sector rotation context."""
        report = analyze_trend(
            symbol=symbol,
            base_dir=self.raw_market_dir,
            target_date=target_date,
        )
        if include_sector_rotation:
            sector = analyze_sector_rotation(
                base_dir=self.raw_market_dir,
                target_date=target_date or report.date,
            )
            report.sector_rotation = sector.to_dict()
        return report

    def run_all(
        self,
        symbols: list[str] | None = None,
        target_date: str | None = None,
    ) -> dict[str, Any]:
        """Run trend analysis for all configured symbols, compute sector rotation, and persist JSON."""
        target_symbols = [s.upper() for s in (symbols or ["NIFTY", "BANKNIFTY", "FINNIFTY", "IT", "PHARMA"])]
        resolved_date = target_date or datetime.now(UTC).date().isoformat()
        sector = analyze_sector_rotation(
            symbols=target_symbols[:3] if len(target_symbols) >= 3 else target_symbols,
            base_dir=self.raw_market_dir,
            target_date=resolved_date,
        )
        prev_trends = self._load_previous_trends(resolved_date)

        reports: dict[str, dict[str, Any]] = {}
        trend_changes: list[str] = []
        errors: list[str] = []

        for sym in target_symbols:
            try:
                rep = analyze_trend(sym, base_dir=self.raw_market_dir, target_date=resolved_date)
                rep.sector_rotation = sector.to_dict()
                reports[sym] = rep.to_dict()

                prev_trend = prev_trends.get(sym)
                if prev_trend and prev_trend != rep.trend:
                    msg = f"{sym}: {prev_trend} -> {rep.trend}"
                    trend_changes.append(msg)
                    logger.info("Trend change detected: %s", msg)
            except Exception as exc:
                logger.warning("Trend analysis skipped for %s: %s", sym, exc)
                errors.append(f"{sym}: {exc}")

        self.processed_trends_dir.mkdir(parents=True, exist_ok=True)
        out_path = self.processed_trends_dir / f"{resolved_date}.json"
        payload = {
            "date": resolved_date,
            "generated_at": datetime.now(UTC).isoformat(),
            "sector_rotation": sector.to_dict(),
            "trend_changes": trend_changes,
            "reports": reports,
            "errors": errors,
        }
        out_path.write_text(json.dumps(payload, indent=2), encoding="utf-8")
        return {**payload, "output_path": str(out_path)}
