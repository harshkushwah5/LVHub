"""Angel One SmartAPI Options Chain fetcher with PCR, Max Pain, IV percentile, and NFO master cache."""

from __future__ import annotations

import json
import time
from collections import deque
from collections.abc import Callable
from datetime import UTC, datetime
from pathlib import Path
from typing import Any
from zoneinfo import ZoneInfo

import httpx

from src.agents.options_chain.db import OptionsChainDB
from src.agents.options_chain.models import OptionsSnapshot, OptionStrike
from src.core.angel_client import AngelClient, angel_rate_gate
from src.core.logging import get_logger

IST = ZoneInfo("Asia/Kolkata")
logger = get_logger("lvhub.options_chain.fetcher")

ANGEL_SCRIP_MASTER_URL = (
    "https://margincalculator.angelbroking.com/OpenAPI_File/files/OpenAPIScripMaster.json"
)
NIFTY_SPOT_TOKEN = "99926000"


def calculate_pcr(strikes: list[OptionStrike]) -> tuple[float, int, int]:
    """Compute (pcr, total_ce_oi, total_pe_oi) across option strikes."""
    total_ce_oi = sum(s.oi for s in strikes if s.option_type == "CE")
    total_pe_oi = sum(s.oi for s in strikes if s.option_type == "PE")
    pcr = round(total_pe_oi / total_ce_oi, 4) if total_ce_oi > 0 else 0.0
    return pcr, total_ce_oi, total_pe_oi


def calculate_max_pain(strikes: list[OptionStrike]) -> float:
    """Find the expiry strike where total option buyer intrinsic payout (writer loss) is minimum."""
    if not strikes:
        return 0.0

    ce_by_strike: dict[float, int] = {}
    pe_by_strike: dict[float, int] = {}
    candidates: set[float] = set()

    for s in strikes:
        candidates.add(s.strike)
        if s.option_type == "CE":
            ce_by_strike[s.strike] = ce_by_strike.get(s.strike, 0) + s.oi
        else:
            pe_by_strike[s.strike] = pe_by_strike.get(s.strike, 0) + s.oi

    if not candidates:
        return 0.0

    best_strike = 0.0
    min_pain = float("inf")
    for k in sorted(candidates):
        ce_loss = sum(max(0.0, k - s) * oi for s, oi in ce_by_strike.items())
        pe_loss = sum(max(0.0, s - k) * oi for s, oi in pe_by_strike.items())
        total_pain = ce_loss + pe_loss
        if total_pain < min_pain:
            min_pain = total_pain
            best_strike = k
    return float(best_strike)


def is_nse_market_open(now: datetime | None = None) -> bool:
    """Return True if NSE F&O market is currently open (Mon-Fri 09:15-15:30 IST)."""
    dt = (now or datetime.now(IST)).astimezone(IST)
    if dt.weekday() >= 5:
        return False
    hm = dt.hour * 60 + dt.minute
    return (9 * 60 + 15) <= hm <= (15 * 60 + 30)


class OptionsChainFetcher:
    """Fetches full NIFTY options chain from Angel One SmartAPI with caching and analytics."""

    def __init__(
        self,
        angel_client: AngelClient | None = None,
        db: OptionsChainDB | None = None,
        instrument_cache_path: str | Path = Path("data/raw/nfo_instruments.json"),
        instrument_loader: Callable[[], list[dict[str, Any]]] | None = None,
        enforce_market_hours: bool = False,
        batch_size: int = 50,
    ) -> None:
        self.angel_client = angel_client or AngelClient()
        self.db = db or OptionsChainDB()
        self.instrument_cache_path = Path(instrument_cache_path)
        self._instrument_loader = instrument_loader
        self.enforce_market_hours = enforce_market_hours
        self.batch_size = max(1, min(batch_size, 50))
        self._iv_history: deque[float] = deque(reversed(self.db.get_recent_ivs(limit=20)), maxlen=20)

    def _load_nfo_instruments(self) -> list[dict[str, Any]]:
        """Load NFO NIFTY option instruments, reusing local JSON cache if < 24h old."""
        if self.instrument_cache_path.is_file():
            age_seconds = time.time() - self.instrument_cache_path.stat().st_mtime
            if age_seconds < 86400:
                try:
                    cached = json.loads(self.instrument_cache_path.read_text(encoding="utf-8"))
                    if isinstance(cached, list) and cached:
                        return cached
                except Exception as exc:
                    logger.warning("Failed reading NFO instrument cache (%s); refreshing.", exc)

        if self._instrument_loader is not None:
            raw_list = self._instrument_loader()
        else:
            resp = httpx.get(ANGEL_SCRIP_MASTER_URL, timeout=30.0)
            resp.raise_for_status()
            raw_list = resp.json()

        filtered = [
            row
            for row in raw_list
            if isinstance(row, dict)
            and str(row.get("exch_seg", "")).upper() == "NFO"
            and str(row.get("name", "")).upper() == "NIFTY"
            and str(row.get("instrumenttype", "")).upper() == "OPTIDX"
        ]
        self.instrument_cache_path.parent.mkdir(parents=True, exist_ok=True)
        self.instrument_cache_path.write_text(json.dumps(filtered), encoding="utf-8")
        return filtered

    @staticmethod
    def _parse_strike_value(raw_strike: Any) -> float:
        val = float(raw_strike or 0.0)
        # Angel OpenAPIScripMaster encodes option strikes scaled by 100 (e.g., 2450000.000000 -> 24500.0)
        if val > 100000.0:
            val = val / 100.0
        return round(val, 2)

    @staticmethod
    def _parse_option_type(symbol: str) -> str | None:
        upper = symbol.upper().strip()
        if upper.endswith("CE"):
            return "CE"
        if upper.endswith("PE"):
            return "PE"
        return None

    def _fetch_nifty_spot(self) -> float:
        try:
            angel_rate_gate.wait()
            resp = self.angel_client.get_market_data("LTP", {"NSE": [NIFTY_SPOT_TOKEN]})
            fetched = (resp or {}).get("data", {}).get("fetched", []) if isinstance(resp, dict) else []
            if fetched:
                return float(fetched[0].get("ltp") or 0.0)
        except Exception as exc:
            logger.warning("Failed fetching NIFTY spot price: %s", exc)
        return 0.0

    def _compute_iv_percentile(self, current_avg_iv: float) -> float:
        if current_avg_iv <= 0.0:
            return 0.0
        history = list(self._iv_history)
        if not history:
            return 50.0
        below_or_equal = sum(1 for v in history if v <= current_avg_iv)
        return round((below_or_equal / len(history)) * 100.0, 2)

    def fetch_chain(
        self,
        expiry: str,
        nifty_spot: float | None = None,
    ) -> OptionsSnapshot:
        """Fetch full NIFTY options chain for `expiry`, compute analytics, and persist snapshot."""
        now_utc = datetime.now(UTC)
        if self.enforce_market_hours and not is_nse_market_open():
            logger.info("NSE market closed; returning empty OptionsSnapshot for expiry=%s", expiry)
            return OptionsSnapshot(timestamp=now_utc, nifty_spot=float(nifty_spot or 0.0))

        try:
            instruments = self._load_nfo_instruments()
        except Exception as exc:
            logger.error("Failed loading NFO instrument master: %s", exc)
            return OptionsSnapshot(timestamp=now_utc, nifty_spot=float(nifty_spot or 0.0))

        exp_upper = expiry.strip().upper()
        contracts: dict[str, dict[str, Any]] = {}
        for row in instruments:
            if str(row.get("expiry", "")).strip().upper() != exp_upper:
                continue
            token = str(row.get("token", "")).strip()
            sym = str(row.get("symbol", "")).strip()
            opt_type = self._parse_option_type(sym)
            strike_val = self._parse_strike_value(row.get("strike"))
            if not token or not opt_type or strike_val <= 0:
                continue
            contracts[token] = {
                "symbol": sym,
                "strike": strike_val,
                "expiry": exp_upper,
                "option_type": opt_type,
                "lot_size": max(1, int(float(row.get("lotsize") or 75))),
                "token": token,
            }

        if not contracts:
            logger.warning("No NIFTY option contracts found for expiry=%s", expiry)
            return OptionsSnapshot(timestamp=now_utc, nifty_spot=float(nifty_spot or 0.0))

        spot = float(nifty_spot) if nifty_spot is not None else self._fetch_nifty_spot()

        strikes: list[OptionStrike] = []
        tokens = list(contracts.keys())
        for i in range(0, len(tokens), self.batch_size):
            batch_tokens = tokens[i : i + self.batch_size]
            try:
                angel_rate_gate.wait()
                resp = self.angel_client.get_market_data("FULL", {"NFO": batch_tokens})
            except Exception as exc:
                logger.warning("Angel getMarketData error for batch %d: %s", i // self.batch_size, exc)
                continue

            if not isinstance(resp, dict) or not resp.get("status"):
                logger.warning("Angel getMarketData returned unsuccessful status: %s", resp)
                continue

            fetched = (resp.get("data") or {}).get("fetched") or []
            for quote in fetched:
                tok = str(quote.get("symbolToken") or quote.get("token") or "").strip()
                meta = contracts.get(tok)
                if not meta:
                    continue

                depth = quote.get("depth") or {}
                buy_book = depth.get("buy") or []
                sell_book = depth.get("sell") or []
                bid = float(quote.get("bid") or (buy_book[0].get("price") if buy_book else 0.0) or 0.0)
                ask = float(quote.get("ask") or (sell_book[0].get("price") if sell_book else 0.0) or 0.0)
                ltp = float(quote.get("ltp") or 0.0)
                oi = int(float(quote.get("opnInterest") or quote.get("oi") or 0))
                volume = int(float(quote.get("tradeVolume") or quote.get("volume") or 0))
                iv = float(quote.get("iv") or quote.get("impliedVolatility") or 0.0)

                strikes.append(
                    OptionStrike(
                        symbol=meta["symbol"],
                        strike=meta["strike"],
                        expiry=meta["expiry"],
                        option_type=meta["option_type"],
                        ltp=ltp,
                        oi=oi,
                        volume=volume,
                        iv=iv,
                        bid=bid,
                        ask=ask,
                        lot_size=meta["lot_size"],
                        token=tok,
                    )
                )

        pcr, total_ce_oi, total_pe_oi = calculate_pcr(strikes)
        max_pain = calculate_max_pain(strikes)
        valid_ivs = [s.iv for s in strikes if s.iv > 0.0]
        avg_iv = round(sum(valid_ivs) / len(valid_ivs), 4) if valid_ivs else 0.0
        iv_percentile = self._compute_iv_percentile(avg_iv)
        if avg_iv > 0.0:
            self._iv_history.append(avg_iv)

        snapshot = OptionsSnapshot(
            timestamp=now_utc,
            nifty_spot=spot,
            strikes=strikes,
            pcr=pcr,
            max_pain=max_pain,
            iv_percentile=iv_percentile,
            total_ce_oi=total_ce_oi,
            total_pe_oi=total_pe_oi,
        )
        self.db.save_snapshot(snapshot, expiry=exp_upper, avg_iv=avg_iv)
        return snapshot
