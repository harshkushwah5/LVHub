-- Session day type classification (recorded at the first cycle of each IST session)
-- and skip counts for shadow measurements (e.g. missing/stale ATM IV for volatility_shadow).
-- Metadata only: never affects consensus, the gate, or paper trades.
CREATE TABLE IF NOT EXISTS session_day_types (
    session_date DATE PRIMARY KEY,
    day_type VARCHAR(20) NOT NULL,
    nearest_expiry DATE,
    event_tag TEXT NOT NULL DEFAULT '',
    calendar_ok BOOLEAN NOT NULL DEFAULT FALSE,
    recorded_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS shadow_skip_counts (
    session_date DATE NOT NULL,
    metric VARCHAR(40) NOT NULL,
    reason VARCHAR(40) NOT NULL,
    count INTEGER NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (session_date, metric, reason)
);
