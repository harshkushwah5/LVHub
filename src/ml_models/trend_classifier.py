"""Scikit-learn trend direction classifier trained on technical features."""

from __future__ import annotations

from pathlib import Path

import joblib
import numpy as np
import pandas as pd
from sklearn.linear_model import LogisticRegression
from sklearn.pipeline import Pipeline
from sklearn.preprocessing import StandardScaler

FEATURE_COLUMNS = [
    "ema_spread",
    "rsi_14",
    "atr_pct",
    "momentum_5",
    "momentum_10",
    "volume_ratio",
]


class TrendPredictorModel:
    """Lightweight regularized logistic classifier predicting next-bar upward move probability."""

    def __init__(self, c_reg: float = 1.0) -> None:
        clf_kwargs: dict[str, object] = {"max_iter": 500, "random_state": 42}
        if c_reg != 1.0:
            clf_kwargs["C"] = c_reg
        self.pipeline = Pipeline(
            steps=[
                ("scaler", StandardScaler()),
                ("clf", LogisticRegression(**clf_kwargs)),
            ]
        )
        self._is_fitted = False
        self._fallback_prob: float = 0.5

    def fit(self, feature_df: pd.DataFrame) -> "TrendPredictorModel":
        """Fit classifier to predict whether the next bar has positive log return."""
        work = feature_df.copy()
        work["target"] = (work["log_return"].shift(-1) > 0.0).astype(int)
        clean = work.dropna(subset=[*FEATURE_COLUMNS, "target"])

        if len(clean) < 20:
            self._is_fitted = False
            self._fallback_prob = float(clean["target"].mean()) if len(clean) > 0 else 0.5
            return self

        unique_classes = clean["target"].nunique()
        if unique_classes < 2:
            self._is_fitted = False
            self._fallback_prob = float(clean["target"].iloc[0])
            return self

        x_train = clean[FEATURE_COLUMNS].to_numpy(dtype=float)
        y_train = clean["target"].to_numpy(dtype=int)
        self.pipeline.fit(x_train, y_train)
        self._is_fitted = True
        return self

    def predict_up_probability(self, feature_df: pd.DataFrame) -> float:
        """Predict probability [0, 1] of an upward move on the latest feature row."""
        if not self._is_fitted:
            return float(np.clip(self._fallback_prob, 0.0, 1.0))

        latest = feature_df[FEATURE_COLUMNS].iloc[[-1]].ffill().fillna(0.0)
        proba = float(self.pipeline.predict_proba(latest.to_numpy(dtype=float))[0, 1])
        return float(np.clip(proba, 0.0, 1.0))

    def save(self, path: Path) -> Path:
        """Persist model bundle to disk via joblib."""
        path.parent.mkdir(parents=True, exist_ok=True)
        joblib.dump(
            {
                "pipeline": self.pipeline,
                "is_fitted": self._is_fitted,
                "fallback_prob": self._fallback_prob,
            },
            path,
        )
        return path

    @classmethod
    def load(cls, path: Path) -> "TrendPredictorModel":
        """Load saved model bundle from disk."""
        bundle = joblib.load(path)
        instance = cls()
        instance.pipeline = bundle["pipeline"]
        instance._is_fitted = bool(bundle["is_fitted"])
        instance._fallback_prob = float(bundle["fallback_prob"])
        return instance
