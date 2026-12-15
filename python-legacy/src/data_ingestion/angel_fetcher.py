"""Angel One SmartAPI market data fetcher (read-only credentials from LVTrade .env)."""

from __future__ import annotations

import asyncio
import time
from collections.abc import Awaitable, Callable
from datetime import datetime, timedelta
from pathlib import Path
from typing import Any
from zoneinfo import ZoneInfo

import pyotp

from src.config import _parse_dotenv
from src.core.circuit_breaker import get_circuit_registry
from src.core.logging import get_logger
from src.core.retry import retry_async_call
from src.core.validators import DataValidationError, validate_candle
from src.core.watchlist import WatchlistManager
from src.data_ingestion.storage import save_market_data

IST = ZoneInfo("Asia/Kolkata")
logger = get_logger("lvhub.angel_fetcher")

# NSE Index tokens on Angel One SmartAPI
INDEX_TOKEN_MAP: dict[str, dict[str, str]] = {
    "NIFTY": {"exchange": "NSE", "symboltoken": "99926000", "tradingsymbol": "Nifty 50"},
    "BANKNIFTY": {"exchange": "NSE", "symboltoken": "99926009", "tradingsymbol": "Nifty Bank"},
    "FINNIFTY": {"exchange": "NSE", "symboltoken": "99926037", "tradingsymbol": "Nifty Fin Service"},
    "IT": {"exchange": "NSE", "symboltoken": "99926008", "tradingsymbol": "Nifty IT"},
    "PHARMA": {"exchange": "NSE", "symboltoken": "99926023", "tradingsymbol": "Nifty Pharma"},
}


class AngelCredentialsError(RuntimeError):
    """Raised when Angel One credentials are missing or incomplete."""


def load_angel_credentials(env_path: str | Path) -> dict[str, str]:
    """Load Angel One credentials from an external .env file in read-only mode."""
    path = Path(env_path)
    if not path.is_file():
        raise FileNotFoundError(f"External LVTrade .env not found: {path}")

    parsed = _parse_dotenv(path)
    creds = {
        "api_key": parsed.get("ANGEL_API_KEY", "").strip(),
        "client_code": parsed.get("ANGEL_CLIENT_CODE", "").strip(),
        "mpin": (parsed.get("ANGEL_MPIN") or parsed.get("ANGEL_PASSWORD") or "").strip(),
        "totp_secret": parsed.get("ANGEL_TOTP_SECRET", "").strip(),
    }
    missing = [k for k, v in creds.items() if not v]
    if missing:
        raise AngelCredentialsError(f"Missing Angel One credentials in {path}: {', '.join(missing)}")
    return creds


class AngelOneFetcher:
    """Fetches daily OHLCV candles from Angel One SmartAPI with 1 req/sec rate limiting."""

    def __init__(
        self,
        lvtrade_env_path: str | Path = Path("D:/harsh/Trade tool/.env"),
        raw_market_dir: str | Path = Path("data/raw/market"),
        min_interval_seconds: float = 1.0,
        smartapi_client: Any | None = None,
        sleep_fn: Callable[[float], Awaitable[None]] = asyncio.sleep,
        clock_fn: Callable[[], float] = time.monotonic,
    ) -> None:
        self.lvtrade_env_path = Path(lvtrade_env_path)
        self.raw_market_dir = Path(raw_market_dir)
        self.min_interval_seconds = min_interval_seconds
        self._client = smartapi_client
        self._sleep_fn = sleep_fn
        self._clock_fn = clock_fn
        self._last_request_at: float | None = None
        self._authenticated: bool = smartapi_client is not None

    async def _throttle(self) -> None:
        """Enforce max 1 request per second against Angel One SmartAPI."""
        if self._last_request_at is not None and self.min_interval_seconds > 0:
            elapsed = self._clock_fn() - self._last_request_at
            remaining = self.min_interval_seconds - elapsed
            if remaining > 0:
                await self._sleep_fn(remaining)
        self._last_request_at = self._clock_fn()

    def _connect_and_login(self) -> Any:
        if self._client is not None and self._authenticated:
            return self._client

        creds = load_angel_credentials(self.lvtrade_env_path)
        if self._client is None:
            from SmartApi import SmartConnect  # type: ignore[import-untyped]

            self._client = SmartConnect(api_key=creds["api_key"])

        totp = pyotp.TOTP(creds["totp_secret"]).now()
        session = self._client.generateSession(creds["client_code"], creds["mpin"], totp)
        if not isinstance(session, dict) or not session.get("status"):
            raise RuntimeError(f"Angel One SmartAPI login failed: {session}")
        self._authenticated = True
        logger.info("Authenticated Angel One SmartAPI session for client=%s", creds["client_code"])
        return self._client

    @staticmethod
    def _normalize_candles(raw_response: dict[str, Any]) -> list[dict[str, Any]]:
        rows = raw_response.get("data") if isinstance(raw_response, dict) else None
        if not rows:
            return []
        candles: list[dict[str, Any]] = []
        for row in rows:
            if not isinstance(row, (list, tuple)) or len(row) < 6:
                continue
            candles.append(
                {
                    "timestamp": str(row[0]),
                    "open": float(row[1]),
                    "high": float(row[2]),
                    "low": float(row[3]),
                    "close": float(row[4]),
                    "volume": float(row[5]),
                }
            )
        return candles

    @staticmethod
    def _is_valid_candle(candle: dict[str, Any]) -> bool:
        try:
            validate_candle(candle)
            return True
        except DataValidationError as exc:
            logger.warning("Dropping invalid candle (%s): %s", candle.get("timestamp"), exc)
            return False

    async def fetch_symbol_candles(
        self,
        symbol: str,
        target_date: str | None = None,
        lookback_days: int = 30,
        token: str | None = None,
    ) -> dict[str, Any]:
        """Fetch daily OHLCV candles for one index/symbol and save CSV to data/raw/market/{date}/."""
        sym_key = symbol.upper()
        if token:
            token_info = {"exchange": "NSE", "symboltoken": str(token), "tradingsymbol": sym_key}
        elif sym_key in INDEX_TOKEN_MAP:
            token_info = INDEX_TOKEN_MAP[sym_key]
        else:
            raise ValueError(f"Unsupported Angel One symbol without token: {symbol}")

        now_ist = datetime.now(IST)
        date_str = target_date or now_ist.date().isoformat()
        from_dt = (now_ist - timedelta(days=lookback_days)).strftime("%Y-%m-%d 09:15")
        to_dt = now_ist.strftime("%Y-%m-%d 15:30")

        params = {
            "exchange": token_info["exchange"],
            "symboltoken": token_info["symboltoken"],
            "interval": "ONE_DAY",
            "fromdate": from_dt,
            "todate": to_dt,
        }

        await self._throttle()
        breaker = get_circuit_registry().get("angel")

        async def _fetch_once() -> Any:
            client = await asyncio.to_thread(self._connect_and_login)
            return await asyncio.to_thread(client.getCandleData, params)

        raw_resp = await breaker.call_async(
            lambda: retry_async_call(
                _fetch_once,
                max_attempts=3,
                backoff=1.0,
                exceptions=(RuntimeError, OSError, TimeoutError),
                sleep_fn=self._sleep_fn,
            )
        )

        if not isinstance(raw_resp, dict) or not raw_resp.get("status", True):
            msg = raw_resp.get("message") if isinstance(raw_resp, dict) else "unknown error"
            raise RuntimeError(f"Angel One getCandleData failed for {sym_key}: {msg}")

        candles = [c for c in self._normalize_candles(raw_resp) if self._is_valid_candle(c)]
        if not candles:
            logger.warning(
                "No candles returned for %s on %s (market closed or missing data).", sym_key, date_str
            )
            return {
                "symbol": sym_key,
                "status": "no_data",
                "candles_count": 0,
                "csv_path": None,
                "stale": True,
            }

        csv_path = save_market_data(
            symbol=sym_key,
            target_date=date_str,
            candles=candles,
            base_dir=self.raw_market_dir,
        )
        latest_ts = candles[-1]["timestamp"][:10]
        stale = latest_ts < date_str
        logger.info(
            "Saved %d candles for %s -> %s (latest=%s, stale=%s)",
            len(candles),
            sym_key,
            csv_path,
            latest_ts,
            stale,
        )
        return {
            "symbol": sym_key,
            "status": "ok",
            "candles_count": len(candles),
            "csv_path": str(csv_path),
            "latest_candle_date": latest_ts,
            "stale": stale,
        }

    async def fetch_indices(
        self,
        symbols: list[str] | None = None,
        target_date: str | None = None,
        lookback_days: int = 30,
    ) -> dict[str, Any]:
        """Fetch daily candles for NIFTY and sector indices, isolating per-symbol errors."""
        target_symbols = symbols or list(INDEX_TOKEN_MAP.keys())
        date_str = target_date or datetime.now(IST).date().isoformat()
        results: dict[str, Any] = {}
        errors: list[str] = []

        for sym in target_symbols:
            try:
                results[sym.upper()] = await self.fetch_symbol_candles(
                    symbol=sym,
                    target_date=date_str,
                    lookback_days=lookback_days,
                )
            except Exception as exc:
                logger.error("Failed fetching %s from Angel One: %s", sym, exc)
                errors.append(f"{sym}: {exc}")
                results[sym.upper()] = {"symbol": sym.upper(), "status": "error", "error": str(exc)}

        return {
            "date": date_str,
            "symbols": results,
            "fetched_count": sum(1 for r in results.values() if r.get("status") == "ok"),
            "errors": errors,
        }

    async def fetch_watchlist_data(
        self,
        watchlist_path: str | Path = Path("config/watchlist.yaml"),
        target_date: str | None = None,
        lookback_days: int = 30,
    ) -> dict[str, Any]:
        """Fetch daily candles for all symbols in config/watchlist.yaml (1 req/sec rate limit)."""
        items = WatchlistManager(watchlist_path).get_watchlist()
        date_str = target_date or datetime.now(IST).date().isoformat()
        results: dict[str, Any] = {}
        errors: list[str] = []

        for item in items:
            try:
                results[item.symbol] = await self.fetch_symbol_candles(
                    symbol=item.symbol,
                    target_date=date_str,
                    lookback_days=lookback_days,
                    token=item.token or None,
                )
            except Exception as exc:
                logger.error("Failed fetching watchlist symbol %s: %s", item.symbol, exc)
                errors.append(f"{item.symbol}: {exc}")
                results[item.symbol] = {"symbol": item.symbol, "status": "error", "error": str(exc)}

        return {
            "date": date_str,
            "symbols": results,
            "fetched_count": sum(1 for r in results.values() if r.get("status") == "ok"),
            "errors": errors,
        }
