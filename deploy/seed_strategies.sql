-- Seed 3 baseline virtual strategies for Strategy Composer (idempotent)

INSERT INTO generated_strategies (name, description, spec, status, created_by)
VALUES (
    'baseline_mtf_bullish',
    'Bullish MTF confluence + bullish trend + calm/normal VIX',
    '{
      "schema_version": 1,
      "name": "baseline_mtf_bullish",
      "description": "Bullish MTF confluence + bullish trend + calm/normal VIX",
      "symbol_filter": ["NIFTY", "BANKNIFTY"],
      "conditions": {
        "logic": "AND",
        "rules": [
          {"indicator": "mtf_direction", "operator": "eq", "value": "bullish"},
          {"indicator": "mtf_confluence", "operator": "gte", "value": 0.65},
          {"indicator": "trend_direction", "operator": "eq", "value": "bullish"},
          {"indicator": "vix_regime", "operator": "in", "value": ["calm", "normal"]}
        ]
      },
      "action": {"direction": "bullish", "option_type": "CE", "confidence_base": 0.70, "confidence_boost_per_extra_condition": 0.05},
      "risk": {"max_position_size_multiplier": 1.0, "stop_loss_pct": 30, "target_risk_multiple": 2.0}
    }'::jsonb,
    'paper',
    'manual'
)
ON CONFLICT (name) DO NOTHING;

INSERT INTO generated_strategies (name, description, spec, status, created_by)
VALUES (
    'baseline_oi_bearish',
    'PCR < 0.7 + short_buildup + elevated VIX',
    '{
      "schema_version": 1,
      "name": "baseline_oi_bearish",
      "description": "PCR < 0.7 + short_buildup + elevated VIX",
      "symbol_filter": ["NIFTY", "BANKNIFTY"],
      "conditions": {
        "logic": "AND",
        "rules": [
          {"indicator": "pcr_oi", "operator": "lt", "value": 0.7},
          {"indicator": "options_oi_buildup", "operator": "eq", "value": "short_buildup"},
          {"indicator": "vix_regime", "operator": "in", "value": ["normal", "elevated"]}
        ]
      },
      "action": {"direction": "bearish", "option_type": "PE", "confidence_base": 0.68, "confidence_boost_per_extra_condition": 0.05},
      "risk": {"max_position_size_multiplier": 1.0, "stop_loss_pct": 30, "target_risk_multiple": 2.0}
    }'::jsonb,
    'paper',
    'manual'
)
ON CONFLICT (name) DO NOTHING;

INSERT INTO generated_strategies (name, description, spec, status, created_by)
VALUES (
    'baseline_pcr_contrarian',
    'PCR > 1.3 + max_pain above spot + normal VIX',
    '{
      "schema_version": 1,
      "name": "baseline_pcr_contrarian",
      "description": "PCR > 1.3 + max_pain above spot + normal VIX",
      "symbol_filter": ["NIFTY", "BANKNIFTY"],
      "conditions": {
        "logic": "AND",
        "rules": [
          {"indicator": "pcr_oi", "operator": "gt", "value": 1.3},
          {"indicator": "max_pain_vs_spot", "operator": "eq", "value": "above"},
          {"indicator": "vix_regime", "operator": "in", "value": ["calm", "normal"]}
        ]
      },
      "action": {"direction": "bullish", "option_type": "CE", "confidence_base": 0.65, "confidence_boost_per_extra_condition": 0.05},
      "risk": {"max_position_size_multiplier": 1.0, "stop_loss_pct": 30, "target_risk_multiple": 2.0}
    }'::jsonb,
    'paper',
    'manual'
)
ON CONFLICT (name) DO NOTHING;
