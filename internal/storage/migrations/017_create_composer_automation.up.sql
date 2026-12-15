-- Track genetic algorithm generations for lineage and reproducibility
CREATE TABLE IF NOT EXISTS composer_generations (
    id SERIAL PRIMARY KEY,
    run_at TIMESTAMPTZ DEFAULT NOW(),
    trigger VARCHAR(30) NOT NULL,
    parents_considered INTEGER DEFAULT 0,
    children_created INTEGER DEFAULT 0,
    children_rejected_dup INTEGER DEFAULT 0,
    children_rejected_invalid INTEGER DEFAULT 0,
    summary JSONB DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_gen_run_at ON composer_generations(run_at DESC);

-- Per-strategy attribution to daily P&L
CREATE TABLE IF NOT EXISTS strategy_attribution (
    id BIGSERIAL PRIMARY KEY,
    strategy_id INTEGER NOT NULL REFERENCES generated_strategies(id) ON DELETE CASCADE,
    date DATE NOT NULL,
    contributed_pnl REAL DEFAULT 0,
    contributed_trades INTEGER DEFAULT 0,
    fired_without_trade INTEGER DEFAULT 0,
    UNIQUE(strategy_id, date)
);
CREATE INDEX IF NOT EXISTS idx_attr_date ON strategy_attribution(date DESC);
CREATE INDEX IF NOT EXISTS idx_attr_strategy ON strategy_attribution(strategy_id);

-- Strategy similarity clusters (dedup / monoculture prevention)
CREATE TABLE IF NOT EXISTS strategy_similarity (
    id BIGSERIAL PRIMARY KEY,
    strategy_id_a INTEGER NOT NULL REFERENCES generated_strategies(id) ON DELETE CASCADE,
    strategy_id_b INTEGER NOT NULL REFERENCES generated_strategies(id) ON DELETE CASCADE,
    similarity_score REAL NOT NULL,
    computed_at TIMESTAMPTZ DEFAULT NOW(),
    UNIQUE(strategy_id_a, strategy_id_b)
);
CREATE INDEX IF NOT EXISTS idx_sim_strategy_a ON strategy_similarity(strategy_id_a);

-- Overfitting detection log
CREATE TABLE IF NOT EXISTS overfitting_alerts (
    id SERIAL PRIMARY KEY,
    strategy_id INTEGER NOT NULL REFERENCES generated_strategies(id) ON DELETE CASCADE,
    detected_at TIMESTAMPTZ DEFAULT NOW(),
    train_win_rate REAL,
    recent_win_rate REAL,
    divergence_pct REAL,
    action_taken VARCHAR(30)
);

-- Pause switch (human veto on automation)
CREATE TABLE IF NOT EXISTS composer_controls (
    id INTEGER PRIMARY KEY DEFAULT 1,
    auto_generation_enabled BOOLEAN DEFAULT TRUE,
    auto_promotion_enabled BOOLEAN DEFAULT FALSE,
    paused_at TIMESTAMPTZ,
    paused_reason TEXT,
    updated_by VARCHAR(100),
    updated_at TIMESTAMPTZ DEFAULT NOW(),
    CHECK (id = 1)
);
INSERT INTO composer_controls (id) VALUES (1) ON CONFLICT DO NOTHING;
