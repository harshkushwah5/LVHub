"""Async Telegram Bot client with 20 msg/min rate limit and exponential backoff retries."""

from __future__ import annotations

import asyncio
import time
from collections import deque
from collections.abc import Awaitable, Callable
from typing import Any

from telegram import Bot
from telegram.constants import ParseMode
from telegram.error import BadRequest, InvalidToken, NetworkError, RetryAfter, TelegramError, TimedOut

from src.core.logging import get_logger

logger = get_logger("lvhub.telegram")

ALERT_ICONS = {
    "INFO": "[INFO]",
    "WARNING": "[WARNING]",
    "CRITICAL": "[CRITICAL]",
}


class TelegramNotConfiguredError(RuntimeError):
    """Raised when Telegram operations are invoked without token or chat ID."""


class TelegramBotClient:
    """Async Telegram Bot wrapper enforcing 20 msg/min rate limits and exponential backoff."""

    def __init__(
        self,
        bot_token: str,
        chat_id: str,
        max_messages_per_minute: int = 20,
        max_retries: int = 3,
        base_backoff_seconds: float = 1.0,
        bot: Any | None = None,
        sleep_fn: Callable[[float], Awaitable[None]] = asyncio.sleep,
        clock_fn: Callable[[], float] = time.monotonic,
    ) -> None:
        self.bot_token = bot_token.strip()
        self.chat_id = str(chat_id).strip()
        self.max_messages_per_minute = max(1, max_messages_per_minute)
        self.max_retries = max(0, max_retries)
        self.base_backoff_seconds = base_backoff_seconds
        self._bot = bot
        self._sleep_fn = sleep_fn
        self._clock_fn = clock_fn
        self._sent_timestamps: deque[float] = deque()

    def _get_bot(self) -> Any:
        if self._bot is not None:
            return self._bot
        if not self.bot_token or not self.chat_id:
            raise TelegramNotConfiguredError("TELEGRAM_BOT_TOKEN or TELEGRAM_CHAT_ID is not configured")
        self._bot = Bot(token=self.bot_token)
        return self._bot

    async def _enforce_rate_limit(self) -> None:
        """Ensure at most max_messages_per_minute (20) messages are sent in any 60-second window."""
        now = self._clock_fn()
        while self._sent_timestamps and (now - self._sent_timestamps[0]) >= 60.0:
            self._sent_timestamps.popleft()

        if len(self._sent_timestamps) >= self.max_messages_per_minute:
            wait_for = 60.0 - (now - self._sent_timestamps[0])
            if wait_for > 0:
                logger.info(
                    "Telegram rate limit reached (%d/min); sleeping %.2fs",
                    self.max_messages_per_minute,
                    wait_for,
                )
                await self._sleep_fn(wait_for)
            now = self._clock_fn()
            while self._sent_timestamps and (now - self._sent_timestamps[0]) >= 60.0:
                self._sent_timestamps.popleft()

        self._sent_timestamps.append(now)

    async def _send_with_retry(self, text: str, parse_mode: str | None = None) -> bool:
        if not self.chat_id or (not self.bot_token and self._bot is None):
            raise TelegramNotConfiguredError("TELEGRAM_BOT_TOKEN or TELEGRAM_CHAT_ID is not configured")

        bot = self._get_bot()
        for attempt in range(self.max_retries + 1):
            try:
                await self._enforce_rate_limit()
                await bot.send_message(
                    chat_id=self.chat_id,
                    text=text,
                    parse_mode=parse_mode,
                )
                return True
            except (InvalidToken, BadRequest) as exc:
                logger.error("Telegram permanent error (token/request): %s", exc)
                raise
            except RetryAfter as exc:
                raw_ra = getattr(exc, "retry_after", self.base_backoff_seconds * (2**attempt))
                delay = float(raw_ra.total_seconds()) if hasattr(raw_ra, "total_seconds") else float(raw_ra)
                logger.warning(
                    "Telegram RetryAfter (attempt %d/%d): waiting %.2fs",
                    attempt + 1,
                    self.max_retries + 1,
                    delay,
                )
                if attempt >= self.max_retries:
                    raise
                await self._sleep_fn(delay)
            except (NetworkError, TimedOut, TelegramError) as exc:
                delay = self.base_backoff_seconds * (2**attempt)
                logger.warning(
                    "Telegram network/API error (attempt %d/%d): %s", attempt + 1, self.max_retries + 1, exc
                )
                if attempt >= self.max_retries:
                    raise
                await self._sleep_fn(delay)
        return False

    async def send_message(self, text: str) -> bool:
        """Send a plain text message to the configured Telegram chat."""
        return await self._send_with_retry(text=text, parse_mode=None)

    async def send_markdown(self, text: str) -> bool:
        """Send a Markdown-formatted message to the configured Telegram chat."""
        return await self._send_with_retry(text=text, parse_mode=ParseMode.MARKDOWN)

    async def send_alert(self, title: str, body: str, level: str = "INFO") -> bool:
        """Send a structured alert (INFO / WARNING / CRITICAL) via Telegram Markdown."""
        norm_level = level.upper().strip()
        if norm_level not in ALERT_ICONS:
            norm_level = "INFO"
        badge = ALERT_ICONS[norm_level]
        formatted = f"*{badge} {title}*\n\n{body}"
        return await self.send_markdown(formatted)
