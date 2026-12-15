CREATE TABLE IF NOT EXISTS research_reports (
    id SERIAL PRIMARY KEY,
    agent_name VARCHAR(50) NOT NULL,
    report_type VARCHAR(50) NOT NULL,
    symbol VARCHAR(20) NOT NULL,
    data JSONB NOT NULL DEFAULT '{}'::jsonb,
    confidence REAL NOT NULL DEFAULT 0.0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_research_reports_agent_name ON research_reports (agent_name);
CREATE INDEX IF NOT EXISTS idx_research_reports_created_at ON research_reports (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_research_reports_symbol ON research_reports (symbol);
