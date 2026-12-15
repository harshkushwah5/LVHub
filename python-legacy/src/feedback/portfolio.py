"""Read-only Portfolio View combining LVTrade open positions, watchlist, and trend alignment."""

from __future__ import annotations

import json
from collections import defaultdict
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from src.core.watchlist import WatchlistManager
from src.data_ingestion.storage import load_market_data
from src.feedback.trade_reader import TradeReader


class PortfolioAnalyzer:
    """Computes open position P&L, sector exposure, trend alignment, and concentration risks."""

    def __init__(
        self,
        lvtrade_db_path: str | Path = Path("D:/harsh/Trade tool/data/trades.db"),
        watchlist_path: str | Path = Path("config/watchlist.yaml"),
        raw_market_dir: str | Path = Path("data/raw/market"),
        processed_trends_dir: str | Path = Path("data/processed/trends"),
    ) -> None:
        self.trade_reader = TradeReader(lvtrade_db_path)
        self.watchlist_manager = WatchlistManager(watchlist_path)
        self.raw_market_dir = Path(raw_market_dir)
        self.processed_trends_dir = Path(processed_trends_dir)

    def _latest_price_for(self, symbol: str, fallback: float) -> float:
        if not self.raw_market_dir.is_dir():
            return fallback
        dates = sorted(p.name for p in self.raw_market_dir.iterdir() if p.is_dir())
        if not dates:
            return fallback
        df = load_market_data(symbol, dates[-1], base_dir=self.raw_market_dir)
        if df.empty:
            return fallback
        return float(df.iloc[-1]["close"])

    def _latest_trends(self) -> dict[str, str]:
        if not self.processed_trends_dir.is_dir():
            return {}
        files = sorted(
            [p for p in self.processed_trends_dir.glob("*.json") if p.name != "latest.json"],
            reverse=True,
        )
        if not files:
            return {}
        try:
            raw = json.loads(files[0].read_text(encoding="utf-8"))
            reports = raw.get("reports", {})
            return {sym.upper(): str(rep.get("trend", "UNKNOWN")) for sym, rep in reports.items()}
        except Exception:
            return {}

    def get_portfolio_summary(
        self, open_positions_override: list[dict[str, Any]] | None = None
    ) -> dict[str, Any]:
        """Return portfolio-level summary, sector exposure, and concentration/correlation risks."""
        open_positions = (
            list(open_positions_override)
            if open_positions_override is not None
            else self.trade_reader.get_open_positions()
        )
        watchlist_map = {it.symbol: it for it in self.watchlist_manager.get_watchlist()}
        trends = self._latest_trends()

        enriched: list[dict[str, Any]] = []
        total_invested = 0.0
        current_value = 0.0
        sector_values: dict[str, float] = defaultdict(float)
        sector_counts: dict[str, int] = defaultdict(int)

        for pos in open_positions:
            sym = str(pos.get("symbol", "")).upper()
            qty = float(pos.get("qty") or 0.0)
            avg_price = float(pos.get("entry_price") or 0.0)
            cur_price = float(pos.get("current_price") or self._latest_price_for(sym, avg_price))

            invested = qty * avg_price
            cur_val = qty * cur_price
            unrealized = cur_val - invested
            total_invested += invested
            current_value += cur_val

            wl_item = watchlist_map.get(sym)
            sector = wl_item.sector if wl_item else str(pos.get("sector") or "OTHER").upper()
            sector_values[sector] += cur_val
            sector_counts[sector] += 1

            trend_lbl = trends.get(sym, "UNKNOWN")
            side = str(pos.get("side") or "BUY").upper()
            aligned = (side == "BUY" and trend_lbl == "BULLISH") or (
                side == "SELL" and trend_lbl == "BEARISH"
            )

            enriched.append(
                {
                    "symbol": sym,
                    "side": side,
                    "qty": qty,
                    "avg_price": round(avg_price, 4),
                    "current_price": round(cur_price, 4),
                    "unrealized_pnl": round(unrealized, 4),
                    "sector": sector,
                    "in_watchlist": sym in watchlist_map,
                    "trend": trend_lbl,
                    "trend_aligned": aligned,
                }
            )

        sector_exposure = {
            sec: round((val / current_value) * 100.0, 2) if current_value > 0 else 0.0
            for sec, val in sorted(sector_values.items())
        }

        risk_warnings: list[str] = []
        if current_value > 0:
            for pos in enriched:
                pos_val = pos["qty"] * pos["current_price"]
                pct = (pos_val / current_value) * 100.0
                if pct > 35.0 and len(enriched) > 1:
                    risk_warnings.append(
                        f"Concentrated position: {pos['symbol']} is {pct:.1f}% of portfolio."
                    )
            for sec, cnt in sector_counts.items():
                if cnt >= 2:
                    risk_warnings.append(f"Correlated holdings: {cnt} open positions in {sec} sector.")

        return {
            "generated_at": datetime.now(UTC).isoformat(),
            "position_count": len(enriched),
            "total_invested": round(total_invested, 4),
            "current_value": round(current_value, 4),
            "unrealized_pnl": round(current_value - total_invested, 4),
            "sector_exposure_pct": sector_exposure,
            "risk_warnings": risk_warnings,
            "positions": enriched,
        }
