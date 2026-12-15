"""Shared Angel One SmartAPI client and 1 req/sec rate gate."""

from __future__ import annotations

import asyncio
import threading
import time
from collections.abc import Awaitable, Callable
from pathlib import Path
from typing import Any

import pyotp

from src.config import _parse_dotenv
from src.core.logging import get_logger

logger = get_logger("lvhub.angel_client")


class AngelRateGate:
    """Thread-safe and async-safe rate limiter for Angel One SmartAPI (max 1 req/sec)."""

    def __init__(
        self,
        min_interval_seconds: float = 1.0,
        clock_fn: Callable[[], float] = time.monotonic,
        sleep_fn: Callable[[float], None] = time.sleep,
        async_sleep_fn: Callable[[float], Awaitable[None]] = asyncio.sleep,
    ) -> None:
        self.min_interval_seconds = min_interval_seconds
        self._clock_fn = clock_fn
        self._sleep_fn = sleep_fn
        self._async_sleep_fn = async_sleep_fn
        self._lock = threading.Lock()
        self._last_request_at: float | None = None

    def wait(self) -> float:
        """Block synchronously until the rate-limit window allows the next call."""
        with self._lock:
            slept = 0.0
            if self._last_request_at is not None and self.min_interval_seconds > 0:
                elapsed = self._clock_fn() - self._last_request_at
                remaining = self.min_interval_seconds - elapsed
                if remaining > 0:
                    self._sleep_fn(remaining)
                    slept = remaining
            self._last_request_at = self._clock_fn()
            return slept

    async def async_wait(self) -> float:
        """Await asynchronously until the rate-limit window allows the next call."""
        slept = 0.0
        if self._last_request_at is not None and self.min_interval_seconds > 0:
            elapsed = self._clock_fn() - self._last_request_at
            remaining = self.min_interval_seconds - elapsed
            if remaining > 0:
                await self._async_sleep_fn(remaining)
                slept = remaining
        self._last_request_at = self._clock_fn()
        return slept


angel_rate_gate = AngelRateGate(min_interval_seconds=1.0)


class AngelClient:
    """Thin reusable Angel One SmartAPI wrapper with rate gating."""

    def __init__(
        self,
        lvtrade_env_path: str | Path = Path("D:/harsh/Trade tool/.env"),
        smartapi_client: Any | None = None,
        rate_gate: AngelRateGate | None = None,
    ) -> None:
        self.lvtrade_env_path = Path(lvtrade_env_path)
        self._client = smartapi_client
        self._authenticated = smartapi_client is not None
        self.rate_gate = rate_gate or angel_rate_gate

    def _load_credentials(self) -> dict[str, str]:
        if not self.lvtrade_env_path.is_file():
            raise FileNotFoundError(f"External LVTrade .env not found: {self.lvtrade_env_path}")
        parsed = _parse_dotenv(self.lvtrade_env_path)
        creds = {
            "api_key": parsed.get("ANGEL_API_KEY", "").strip(),
            "client_code": parsed.get("ANGEL_CLIENT_CODE", "").strip(),
            "mpin": (parsed.get("ANGEL_MPIN") or parsed.get("ANGEL_PASSWORD") or "").strip(),
            "totp_secret": parsed.get("ANGEL_TOTP_SECRET", "").strip(),
        }
        missing = [k for k, v in creds.items() if not v]
        if missing:
            raise RuntimeError(f"Missing Angel One credentials: {', '.join(missing)}")
        return creds

    def connect(self) -> Any:
        """Return an authenticated SmartConnect instance."""
        if self._client is not None and self._authenticated:
            return self._client

        creds = self._load_credentials()
        if self._client is None:
            from SmartApi import SmartConnect  # type: ignore[import-untyped]

            self._client = SmartConnect(api_key=creds["api_key"])

        totp = pyotp.TOTP(creds["totp_secret"]).now()
        session = self._client.generateSession(creds["client_code"], creds["mpin"], totp)
        if not isinstance(session, dict) or not session.get("status"):
            raise RuntimeError(f"Angel One SmartAPI login failed: {session}")
        self._authenticated = True
        logger.info("AngelClient authenticated for client=%s", creds["client_code"])
        return self._client

    def get_market_data(self, mode: str, exchange_tokens: dict[str, list[str]]) -> dict[str, Any]:
        """Call SmartAPI getMarketData with angel_rate_gate throttling."""
        client = self.connect()
        self.rate_gate.wait()
        return client.getMarketData(mode, exchange_tokens)

    def get_ltp_data(self, exchange: str, tradingsymbol: str, symboltoken: str) -> dict[str, Any]:
        """Call SmartAPI ltpData with angel_rate_gate throttling."""
        client = self.connect()
        self.rate_gate.wait()
        return client.ltpData(exchange, tradingsymbol, symboltoken)
