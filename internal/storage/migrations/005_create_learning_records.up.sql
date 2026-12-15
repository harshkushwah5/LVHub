CREATE TABLE IF NOT EXISTS learning_records (
    id SERIAL PRIMARY KEY,
    agent_name VARCHAR(50) NOT NULL,
    pattern_type VARCHAR(50) NOT NULL,
    observation JSONB NOT NULL DEFAULT '{}'::jsonb,
    accuracy REAL NOT NULL DEFAULT 0.0,
    sample_count INTEGER NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_learning_records_agent_name ON learning_records (agent_name);
CREATE UNIQUE INDEX IF NOT EXISTS idx_learning_records_agent_pattern ON learning_records (agent_name, pattern_type);
