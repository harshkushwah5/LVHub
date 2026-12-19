-- Agent scorecard ledger: one row per fresh agent prediction per research cycle, scored later
-- against the cycle spots 30 minutes on and at the session close.
CREATE TABLE IF NOT EXISTS agent_predictions (
    id BIGSERIAL PRIMARY KEY,
    cycle_at TIMESTAMPTZ NOT NULL,
    agent VARCHAR(50) NOT NULL,
    agent_version VARCHAR(30) NOT NULL,
    build VARCHAR(80) NOT NULL DEFAULT '',
    symbol VARCHAR(20) NOT NULL,
    direction VARCHAR(10) NOT NULL,
    confidence DOUBLE PRECISION,
    spot DOUBLE PRECISION,
    details JSONB NOT NULL DEFAULT '{}'::jsonb,
    spot_30m DOUBLE PRECISION,
    move_30m_pct DOUBLE PRECISION,
    outcome_30m VARCHAR(10),
    spot_close DOUBLE PRECISION,
    move_close_pct DOUBLE PRECISION,
    outcome_close VARCHAR(10),
    scored_at TIMESTAMPTZ,
    CONSTRAINT agent_predictions_agent_symbol_cycle_key UNIQUE (agent, symbol, cycle_at)
);
CREATE INDEX IF NOT EXISTS idx_agent_predictions_agent_cycle ON agent_predictions(agent, cycle_at);
CREATE INDEX IF NOT EXISTS idx_agent_predictions_unscored ON agent_predictions(cycle_at) WHERE scored_at IS NULL;
