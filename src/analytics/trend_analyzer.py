"""Market trend and regime analysis engine."""

from __future__ import annotations

import numpy as np

from src.ml_models.trend_classifier import TrendPredictorModel
from src.preprocessing.features import bars_to_dataframe, compute_technical_features
from src.schemas.contracts import (
    ActionRecommendation,
    MarketRegime,
    TrendDirection,
    TrendRequest,
    TrendSignal,
)


def analyze_trend(
    request: TrendRequest,
    high_vol_threshold: float = 0.80,
) -> TrendSignal:
    """Analyze OHLCV bars to classify market trend, regime, and confidence."""
    df = bars_to_dataframe(request.bars)
    feat = compute_technical_features(df)
    latest = feat.iloc[-1]

    ema_fast = float(latest["ema_fast"])
    ema_slow = float(latest["ema_slow"])
    ema_spread = float(latest["ema_spread"]) if not np.isnan(latest["ema_spread"]) else 0.0
    rsi_14 = float(latest["rsi_14"])
    realized_vol = float(latest["realized_volatility"])
    mom_5 = float(latest["momentum_5"])

    # Combine technical momentum with ML up-probability when enough history exists
    tech_score = float(np.tanh(ema_spread * 25.0 + mom_5 * 10.0 + (rsi_14 - 50.0) / 25.0))
    if len(feat) >= 40:
        model = TrendPredictorModel().fit(feat)
        ml_prob = model.predict_up_probability(feat)
        ml_score = (ml_prob - 0.5) * 2.0
        momentum_score = float(np.clip(0.65 * tech_score + 0.35 * ml_score, -1.0, 1.0))
    else:
        momentum_score = float(np.clip(tech_score, -1.0, 1.0))

    if momentum_score >= 0.15:
        direction = TrendDirection.BULLISH
    elif momentum_score <= -0.15:
        direction = TrendDirection.BEARISH
    else:
        direction = TrendDirection.NEUTRAL

    if realized_vol >= high_vol_threshold:
        regime = MarketRegime.HIGH_VOLATILITY
    elif direction == TrendDirection.BULLISH and ema_spread > 0.0:
        regime = MarketRegime.BULL_TRENDING
    elif direction == TrendDirection.BEARISH and ema_spread < 0.0:
        regime = MarketRegime.BEAR_TRENDING
    else:
        regime = MarketRegime.SIDEWAYS_RANGE

    if regime == MarketRegime.HIGH_VOLATILITY and abs(momentum_score) < 0.45:
        action = ActionRecommendation.REDUCE_RISK
    elif direction == TrendDirection.BULLISH:
        action = ActionRecommendation.BUY
    elif direction == TrendDirection.BEARISH:
        action = ActionRecommendation.SELL
    else:
        action = ActionRecommendation.HOLD

    confidence = float(
        np.clip(
            abs(momentum_score) * 0.85 + (0.15 if regime != MarketRegime.HIGH_VOLATILITY else 0.0), 0.05, 0.99
        )
    )

    return TrendSignal(
        symbol=request.symbol,
        timeframe=request.timeframe,
        direction=direction,
        regime=regime,
        action=action,
        confidence=round(confidence, 4),
        momentum_score=round(momentum_score, 4),
        ema_fast=round(ema_fast, 6),
        ema_slow=round(ema_slow, 6),
        rsi_14=round(rsi_14, 2),
        realized_volatility=round(realized_vol, 4),
    )
