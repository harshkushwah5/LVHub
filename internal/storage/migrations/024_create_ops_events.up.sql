-- Operational events, from 2026-12-20b on: process start (with bridge and consensus mode), bridge
-- mode changes, and stall / agent-failure incidents opening and closing. The 'recording' row marks
-- when this table began; sessions before it cannot be judged for stalls or bridge mode.
CREATE TABLE IF NOT EXISTS ops_events (
    id BIGSERIAL PRIMARY KEY,
    at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    kind VARCHAR(30) NOT NULL,
    event VARCHAR(10) NOT NULL,
    subject VARCHAR(50) NOT NULL DEFAULT '',
    details JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX IF NOT EXISTS idx_ops_events_at ON ops_events(at);
INSERT INTO ops_events (kind, event, details) VALUES ('recording', 'start', '{"note": "ops_events recording began (migration 024)"}');
