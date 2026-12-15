# LVHub Strategy Composer — Baseline Strategies

The Strategy Composer represents virtual trading strategies as validated JSON specs (`StrategySpec` schema v1) referencing curated `Primitives`. All new strategies start in `paper` status and are never auto-promoted to `live` without operator approval after 50+ paper trades and statistically significant edge (`p < 0.05`).

## Seeded Baseline Strategies (`deploy/seed_strategies.sql`)

### 1. `baseline_mtf_bullish` (CE)
- **Conditions:** `mtf_direction == "bullish"` AND `mtf_confluence >= 0.65` AND `trend_direction == "bullish"` AND `vix_regime in ["calm", "normal"]`
- **Rationale:** Captures trend-following upside breakouts when multi-timeframe structure and daily trend align in low-to-normal volatility regimes.

### 2. `baseline_oi_bearish` (PE)
- **Conditions:** `pcr_oi < 0.7` AND `options_oi_buildup == "short_buildup"` AND `vix_regime in ["normal", "elevated"]`
- **Rationale:** Identifies bearish momentum driven by aggressive call writing / short buildup alongside rising volatility.

### 3. `baseline_pcr_contrarian` (CE)
- **Conditions:** `pcr_oi > 1.3` AND `max_pain_vs_spot == "above"` AND `vix_regime in ["calm", "normal"]`
- **Rationale:** Mean-reversion long setup when put writing becomes crowded (oversold PCR > 1.3) while options max pain sits above spot.

## Safety Invariants
- `risk.max_position_size_multiplier` is capped at `1.0` during `StrategySpec.Validate()`.
- `paper` strategies can only open internal paper positions and never forward signals to LVTrade.
- All strategies remain subject to `RiskManagerV2` kill switches and daily loss limits.
