CREATE TABLE IF NOT EXISTS pattern_observations (
    id SERIAL PRIMARY KEY,
    pattern_type VARCHAR(100) NOT NULL,
    conditions JSONB NOT NULL DEFAULT '{}',
    outcome VARCHAR(20) NOT NULL,
    pnl REAL DEFAULT 0,
    observed_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_patterns_type ON pattern_observations(pattern_type);
CREATE INDEX IF NOT EXISTS idx_patterns_observed ON pattern_observations(observed_at DESC);

CREATE TABLE IF NOT EXISTS param_configs (
    id SERIAL PRIMARY KEY,
    strategy_name VARCHAR(100) NOT NULL,
    params JSONB NOT NULL DEFAULT '{}',
    win_rate REAL DEFAULT 0,
    avg_pnl REAL DEFAULT 0,
    sample_count INTEGER DEFAULT 0,
    is_active BOOLEAN DEFAULT FALSE,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_params_strategy ON param_configs(strategy_name);
CREATE INDEX IF NOT EXISTS idx_params_active ON param_configs(is_active) WHERE is_active = TRUE;

CREATE TABLE IF NOT EXISTS ab_tests (
    id SERIAL PRIMARY KEY,
    test_name VARCHAR(100) NOT NULL,
    variant_a JSONB NOT NULL DEFAULT '{}',
    variant_b JSONB NOT NULL DEFAULT '{}',
    a_wins INTEGER DEFAULT 0,
    b_wins INTEGER DEFAULT 0,
    a_total_pnl REAL DEFAULT 0,
    b_total_pnl REAL DEFAULT 0,
    status VARCHAR(20) DEFAULT 'running',
    started_at TIMESTAMPTZ DEFAULT NOW(),
    ended_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_ab_status ON ab_tests(status);
