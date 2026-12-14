"""Unit tests for ingestion, preprocessing, ML, and analytics modules."""

from __future__ import annotations

from datetime import datetime, timedelta, timezone
from pathlib import Path

from src.analytics.portfolio_optimizer import optimize_portfolio
from src.analytics.risk_sizing import analyze_risk_and_sizing
from src.analytics.sentiment_analyzer import analyze_sentiment
from src.analytics.trade_miner import mine_trade_history
from src.analytics.trend_analyzer import analyze_trend
from src.data_ingestion.market_loader import (
    generate_synthetic_ohlcv,
    generate_synthetic_trades,
    load_ohlcv_file,
    save_ohlcv_parquet,
)
from src.ml_models.trend_classifier import TrendPredictorModel
from src.preprocessing.features import bars_to_dataframe, compute_technical_features
from src.schemas.contracts import (
    NewsItem,
    PortfolioOptimizationRequest,
    RiskSizingRequest,
    SentimentLabel,
    SentimentRequest,
    TradeMiningRequest,
    TrendDirection,
    TrendRequest,
)


def test_parquet_ingestion_roundtrip(tmp_path: Path) -> None:
    bars = generate_synthetic_ohlcv(n_bars=30, seed=11)
    target = tmp_path / "btc_1h.parquet"
    save_ohlcv_parquet(bars, target)
    loaded = load_ohlcv_file(target)
    assert len(loaded) == len(bars)
    assert loaded[0].close == bars[0].close


def test_trend_analyzer_detects_strong_uptrend() -> None:
    bars = generate_synthetic_ohlcv(n_bars=90, drift=0.008, volatility=0.004, seed=5)
    signal = analyze_trend(TrendRequest(symbol="BTCUSDT", timeframe="1h", bars=bars))
    assert signal.direction == TrendDirection.BULLISH
    assert signal.momentum_score > 0.15
    assert 0.0 <= signal.rsi_14 <= 100.0


def test_trend_model_save_and_load(tmp_path: Path) -> None:
    bars = generate_synthetic_ohlcv(n_bars=100, drift=0.002, volatility=0.015, seed=9)
    feat = compute_technical_features(bars_to_dataframe(bars))
    model = TrendPredictorModel().fit(feat)
    prob_before = model.predict_up_probability(feat)

    model_path = tmp_path / "trend.joblib"
    model.save(model_path)
    loaded = TrendPredictorModel.load(model_path)
    prob_after = loaded.predict_up_probability(feat)

    assert 0.0 <= prob_before <= 1.0
    assert abs(prob_before - prob_after) < 1e-9


def test_trade_miner_metrics_and_empty_strategy() -> None:
    trades = generate_synthetic_trades(n_trades=24, seed=3)
    insight = mine_trade_history(TradeMiningRequest(strategy_id="momentum-v1", trades=trades))
    assert insight.total_trades == 24
    assert 0.0 <= insight.win_rate <= 1.0
    assert len(insight.regime_breakdown) >= 1
    assert insight.recommendations

    empty = mine_trade_history(TradeMiningRequest(strategy_id="nonexistent", trades=trades))
    assert empty.total_trades == 0


def test_risk_sizing_var_cvar_and_stop_loss_cap() -> None:
    returns = [-0.03, -0.02, -0.01, 0.01, 0.015, 0.02, 0.005, -0.005, 0.012, -0.018] * 3
    rec = analyze_risk_and_sizing(
        RiskSizingRequest(
            symbol="BTCUSDT",
            portfolio_equity=100_000.0,
            entry_price=50_000.0,
            stop_loss_price=45_000.0,  # 10% stop -> 2% equity risk caps size at 20%
            returns=returns,
            win_rate_estimate=0.60,
            reward_to_risk_ratio=2.0,
            max_position_fraction=0.35,
        ),
        default_max_fraction=0.35,
        kelly_multiplier=0.5,
    )
    assert rec.cvar_95 >= rec.var_95 >= 0.0
    assert 0.0 <= rec.recommended_position_fraction <= 0.2001
    assert rec.recommended_notional <= 100_000.0 * 0.2001


def test_sentiment_analyzer_scores_and_negation() -> None:
    now = datetime(2026, 6, 1, 12, 0, tzinfo=timezone.utc)
    pos_req = SentimentRequest(
        symbol="BTCUSDT",
        items=[
            NewsItem(
                source="wire",
                title="Massive institutional inflows fuel bullish breakout",
                published_at=now - timedelta(hours=1),
                author_credibility=0.95,
            ),
            NewsItem(
                source="social",
                title="Not bearish at all, strong accumulation continues",
                published_at=now - timedelta(hours=2),
                author_credibility=0.8,
            ),
        ],
    )
    res = analyze_sentiment(pos_req, reference_time=now)
    assert res.label == SentimentLabel.POSITIVE
    assert res.score > 0.12
    assert res.item_count == 2


def test_portfolio_optimizer_constraints() -> None:
    returns_matrix = {
        "BTCUSDT": [0.01, -0.005, 0.008, 0.004, -0.002] * 6,
        "ETHUSDT": [0.012, -0.008, 0.006, 0.005, -0.003] * 6,
        "SOLUSDT": [0.015, -0.015, 0.01, 0.002, -0.006] * 6,
    }
    suggestion = optimize_portfolio(
        PortfolioOptimizationRequest(
            symbols=["BTCUSDT", "ETHUSDT", "SOLUSDT"],
            returns_matrix=returns_matrix,
            current_weights={"BTCUSDT": 0.9, "ETHUSDT": 0.1, "SOLUSDT": 0.0},
            max_weight_per_asset=0.5,
            rebalance_threshold=0.05,
        )
    )
    total_w = sum(suggestion.target_weights.values())
    assert abs(total_w - 1.0) < 1e-2
    assert all(0.0 <= w <= 0.5001 for w in suggestion.target_weights.values())
    assert suggestion.rebalance_recommended is True
