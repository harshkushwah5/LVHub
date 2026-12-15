"""Tests for TelegramBotClient (plain/markdown/alerts, 20/min rate limit, backoff retries)."""

from __future__ import annotations

import asyncio

import pytest
from telegram.error import InvalidToken, NetworkError, RetryAfter

from src.integrations.telegram_client import TelegramBotClient, TelegramNotConfiguredError


def test_telegram_unconfigured_raises() -> None:
    client = TelegramBotClient(bot_token="", chat_id="")
    with pytest.raises(TelegramNotConfiguredError):
        asyncio.run(client.send_message("hello"))


def test_telegram_send_message_markdown_and_alert() -> None:
    sent: list[dict] = []

    class _MockBot:
        async def send_message(self, chat_id: str, text: str, parse_mode: str | None = None):
            sent.append({"chat_id": chat_id, "text": text, "parse_mode": parse_mode})

    client = TelegramBotClient(bot_token="123:abc", chat_id="999", bot=_MockBot())
    assert asyncio.run(client.send_message("Plain hello")) is True
    assert asyncio.run(client.send_markdown("*Bold* text")) is True
    assert asyncio.run(client.send_alert("Gate Alert", "Confidence low", level="WARNING")) is True

    assert len(sent) == 3
    assert sent[0]["parse_mode"] is None
    assert sent[1]["parse_mode"] == "Markdown"
    assert "[WARNING] Gate Alert" in sent[2]["text"]


def test_telegram_rate_limit_and_exponential_backoff() -> None:
    fake_now = 100.0
    sleeps: list[float] = []

    def _clock() -> float:
        return fake_now

    async def _sleep(sec: float) -> None:
        nonlocal fake_now
        sleeps.append(sec)
        fake_now += sec

    attempts = 0

    class _FlakyBot:
        async def send_message(self, chat_id: str, text: str, parse_mode: str | None = None):
            nonlocal attempts
            attempts += 1
            if attempts == 1:
                raise NetworkError("temporary glitch")
            if attempts == 2:
                raise RetryAfter(2)

    client = TelegramBotClient(
        bot_token="123:abc",
        chat_id="999",
        max_messages_per_minute=2,
        max_retries=3,
        base_backoff_seconds=1.0,
        bot=_FlakyBot(),
        sleep_fn=_sleep,
        clock_fn=_clock,
    )
    assert asyncio.run(client.send_message("retry test")) is True
    assert attempts == 3
    assert sleeps[:2] == [1.0, 2.0]


def test_telegram_invalid_token_does_not_retry() -> None:
    calls = 0

    class _BadTokenBot:
        async def send_message(self, chat_id: str, text: str, parse_mode: str | None = None):
            nonlocal calls
            calls += 1
            raise InvalidToken("Unauthorized")

    client = TelegramBotClient(bot_token="bad", chat_id="999", max_retries=3, bot=_BadTokenBot())
    with pytest.raises(InvalidToken):
        asyncio.run(client.send_message("fail"))
    assert calls == 1
