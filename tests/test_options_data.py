"""Tests for Day 22 Options Chain data layer (models, DB, PCR, max pain, mocked fetcher)."""

from __future__ import annotations

from pathlib import Path
from unittest.mock import MagicMock

import pytest
from pydantic import ValidationError

from src.agents.options_chain.db import OptionsChainDB
from src.agents.options_chain.fetcher import OptionsChainFetcher, calculate_max_pain, calculate_pcr
from src.agents.options_chain.models import OptionsSignal, OptionsSnapshot, OptionStrike
from src.core.angel_client import AngelClient, AngelRateGate


def test_options_models_validation() -> None:
    strike = OptionStrike(
        symbol="NIFTY24DEC24500CE",
        strike=24500.0,
        expiry="24DEC2026",
        option_type="CE",
        ltp=150.0,
        oi=120000,
        volume=45000,
        iv=14.2,
        bid=149.0,
        ask=151.0,
        lot_size=75,
        token="50001",
    )
    assert strike.spread_pct == pytest.approx(1.3333, rel=1e-3)

    with pytest.raises(ValidationError):
        OptionStrike(
            symbol="BAD",
            strike=-100.0,
            expiry="24DEC2026",
            option_type="CE",
        )

    with pytest.raises(ValidationError):
        OptionStrike(
            symbol="BAD",
            strike=24500.0,
            expiry="24DEC2026",
            option_type="XX",  # type: ignore[arg-type]
        )

    sig = OptionsSignal(
        direction="CE",
        confidence=78.5,
        strike=24500.0,
        expiry="24DEC2026",
        premium=150.0,
        lot_size=75,
        stop_loss=110.0,
        reason="Bullish PCR + breakout",
    )
    assert sig.direction == "CE"

    with pytest.raises(ValidationError):
        OptionsSignal(direction="WAIT", confidence=150.0)


def test_pcr_and_max_pain_calculations() -> None:
    strikes = [
        OptionStrike(symbol="N24400CE", strike=24400, expiry="24DEC", option_type="CE", oi=100),
        OptionStrike(symbol="N24400PE", strike=24400, expiry="24DEC", option_type="PE", oi=500),
        OptionStrike(symbol="N24500CE", strike=24500, expiry="24DEC", option_type="CE", oi=400),
        OptionStrike(symbol="N24500PE", strike=24500, expiry="24DEC", option_type="PE", oi=400),
        OptionStrike(symbol="N24600CE", strike=24600, expiry="24DEC", option_type="CE", oi=600),
        OptionStrike(symbol="N24600PE", strike=24600, expiry="24DEC", option_type="PE", oi=100),
    ]
    pcr, ce_oi, pe_oi = calculate_pcr(strikes)
    assert ce_oi == 1100
    assert pe_oi == 1000
    assert pcr == pytest.approx(1000 / 1100, rel=1e-4)

    # Hand-computed pain:
    # K=24400: pe_loss = 100*400 + 200*100 = 60,000
    # K=24500: ce_loss = 100*100 = 10,000; pe_loss = 100*100 = 10,000 -> total 20,000 (minimum)
    # K=24600: ce_loss = 200*100 + 100*400 = 60,000
    assert calculate_max_pain(strikes) == 24500.0
    assert calculate_pcr([]) == (0.0, 0, 0)
    assert calculate_max_pain([]) == 0.0


def test_fetcher_with_mocked_angel_api_cache_and_db(tmp_path: Path) -> None:
    instruments = [
        {
            "token": "101",
            "symbol": "NIFTY24DEC2624500CE",
            "name": "NIFTY",
            "expiry": "24DEC2026",
            "strike": "2450000.000000",
            "lotsize": "75",
            "instrumenttype": "OPTIDX",
            "exch_seg": "NFO",
        },
        {
            "token": "102",
            "symbol": "NIFTY24DEC2624500PE",
            "name": "NIFTY",
            "expiry": "24DEC2026",
            "strike": "2450000.000000",
            "lotsize": "75",
            "instrumenttype": "OPTIDX",
            "exch_seg": "NFO",
        },
    ]
    loader_calls = 0

    def mock_loader() -> list[dict]:
        nonlocal loader_calls
        loader_calls += 1
        return instruments

    smartapi = MagicMock()

    def mock_get_market_data(mode: str, exchange_tokens: dict) -> dict:
        if "NSE" in exchange_tokens:
            return {"status": True, "data": {"fetched": [{"symbolToken": "99926000", "ltp": 24520.0}]}}
        return {
            "status": True,
            "data": {
                "fetched": [
                    {
                        "symbolToken": "101",
                        "ltp": 140.0,
                        "opnInterest": 200000,
                        "tradeVolume": 50000,
                        "iv": 13.5,
                        "depth": {"buy": [{"price": 139.5}], "sell": [{"price": 140.5}]},
                    },
                    {
                        "symbolToken": "102",
                        "ltp": 115.0,
                        "opnInterest": 260000,
                        "tradeVolume": 60000,
                        "iv": 14.5,
                        "depth": {"buy": [{"price": 114.5}], "sell": [{"price": 115.5}]},
                    },
                ]
            },
        }

    smartapi.getMarketData.side_effect = mock_get_market_data
    gate = AngelRateGate(min_interval_seconds=0.0)
    angel_client = AngelClient(smartapi_client=smartapi, rate_gate=gate)
    db = OptionsChainDB(db_path=tmp_path / "options_chain.db")

    fetcher = OptionsChainFetcher(
        angel_client=angel_client,
        db=db,
        instrument_cache_path=tmp_path / "nfo_instruments.json",
        instrument_loader=mock_loader,
    )

    snap1 = fetcher.fetch_chain("24DEC2026")
    assert isinstance(snap1, OptionsSnapshot)
    assert snap1.nifty_spot == 24520.0
    assert len(snap1.strikes) == 2
    assert snap1.total_ce_oi == 200000
    assert snap1.total_pe_oi == 260000
    assert snap1.pcr == 1.3
    assert snap1.max_pain == 24500.0
    assert snap1.iv_percentile == 50.0
    assert loader_calls == 1

    # Second call reuses < 24h cached NFO instrument master
    snap2 = fetcher.fetch_chain("24DEC2026")
    assert loader_calls == 1
    assert snap2.iv_percentile == 100.0

    # Verify DB persistence (snapshots + signals)
    recent_snaps = db.get_recent_snapshots(limit=5)
    assert len(recent_snaps) == 2
    assert len(recent_snaps[0]["top_oi_strikes"]) == 2

    sig = OptionsSignal(
        direction="PE",
        confidence=72.0,
        strike=24500.0,
        expiry="24DEC2026",
        premium=115.0,
        lot_size=75,
        stop_loss=85.0,
        reason="Test signal",
    )
    db.save_signal(sig, context={"pcr": snap2.pcr})
    recent_sigs = db.get_recent_signals(limit=5)
    assert len(recent_sigs) == 1
    assert recent_sigs[0]["context"]["pcr"] == 1.3


def test_fetcher_handles_api_error_gracefully(tmp_path: Path) -> None:
    smartapi = MagicMock()
    smartapi.getMarketData.side_effect = RuntimeError("Angel timeout")
    angel_client = AngelClient(smartapi_client=smartapi, rate_gate=AngelRateGate(min_interval_seconds=0.0))
    db = OptionsChainDB(db_path=tmp_path / "options_chain.db")

    fetcher = OptionsChainFetcher(
        angel_client=angel_client,
        db=db,
        instrument_cache_path=tmp_path / "nfo_instruments.json",
        instrument_loader=lambda: [
            {
                "token": "101",
                "symbol": "NIFTY24DEC2624500CE",
                "name": "NIFTY",
                "expiry": "24DEC2026",
                "strike": "2450000.000000",
                "lotsize": "75",
                "instrumenttype": "OPTIDX",
                "exch_seg": "NFO",
            }
        ],
    )
    snap = fetcher.fetch_chain("24DEC2026", nifty_spot=24500.0)
    assert snap.strikes == []
    assert snap.pcr == 0.0
    assert snap.max_pain == 0.0
