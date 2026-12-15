CREATE TABLE IF NOT EXISTS correlation_data (
    id SERIAL PRIMARY KEY,
    pair VARCHAR(50) NOT NULL,
    correlation REAL NOT NULL,
    window_days INTEGER NOT NULL,
    computed_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_corr_pair ON correlation_data(pair);

CREATE TABLE IF NOT EXISTS session_profiles (
    id SERIAL PRIMARY KEY,
    session_name VARCHAR(30) NOT NULL UNIQUE,
    avg_volume BIGINT,
    avg_volatility REAL,
    win_rate REAL,
    avg_move_pct REAL,
    sample_days INTEGER DEFAULT 0,
    updated_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_session_name ON session_profiles(session_name);
