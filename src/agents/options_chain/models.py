"""Pydantic models for the Options Chain Agent."""

from __future__ import annotations

from datetime import UTC, datetime
from typing import Literal

from pydantic import BaseModel, Field, model_validator


class OptionStrike(BaseModel):
    """Single option contract quote and Greek/OI snapshot."""

    symbol: str = Field(..., min_length=1)
    strike: float = Field(..., gt=0)
    expiry: str = Field(..., min_length=1)
    option_type: Literal["CE", "PE"]
    ltp: float = Field(default=0.0, ge=0.0)
    oi: int = Field(default=0, ge=0)
    volume: int = Field(default=0, ge=0)
    iv: float = Field(default=0.0, ge=0.0)
    bid: float = Field(default=0.0, ge=0.0)
    ask: float = Field(default=0.0, ge=0.0)
    spread_pct: float = Field(default=0.0, ge=0.0)
    lot_size: int = Field(default=75, ge=1)
    token: str = Field(default="")

    @model_validator(mode="after")
    def _compute_spread_if_missing(self) -> OptionStrike:
        if self.spread_pct == 0.0 and self.ask > self.bid and self.ask > 0:
            mid = (self.bid + self.ask) / 2.0
            if mid > 0:
                self.spread_pct = round(((self.ask - self.bid) / mid) * 100.0, 4)
        return self


class OptionsSnapshot(BaseModel):
    """Full options chain snapshot with aggregate OI, PCR, max pain, and IV percentile."""

    timestamp: datetime = Field(default_factory=lambda: datetime.now(UTC))
    nifty_spot: float = Field(..., ge=0.0)
    strikes: list[OptionStrike] = Field(default_factory=list)
    pcr: float = Field(default=0.0, ge=0.0)
    max_pain: float = Field(default=0.0, ge=0.0)
    iv_percentile: float = Field(default=0.0, ge=0.0, le=100.0)
    total_ce_oi: int = Field(default=0, ge=0)
    total_pe_oi: int = Field(default=0, ge=0)


class OptionsSignal(BaseModel):
    """Actionable or WAIT options signal produced from chain analysis."""

    timestamp: datetime = Field(default_factory=lambda: datetime.now(UTC))
    direction: Literal["CE", "PE", "WAIT"]
    confidence: float = Field(..., ge=0.0, le=100.0)
    strike: float = Field(default=0.0, ge=0.0)
    expiry: str = Field(default="")
    premium: float = Field(default=0.0, ge=0.0)
    lot_size: int = Field(default=75, ge=1)
    stop_loss: float = Field(default=0.0, ge=0.0)
    reason: str = Field(default="")
