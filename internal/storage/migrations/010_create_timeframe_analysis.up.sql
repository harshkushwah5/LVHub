CREATE TABLE IF NOT EXISTS multi_tf_analysis (
    id SERIAL PRIMARY KEY,
    symbol VARCHAR(20) NOT NULL,
    tf_1m JSONB DEFAULT '{}',
    tf_5m JSONB DEFAULT '{}',
    tf_15m JSONB DEFAULT '{}',
    tf_daily JSONB DEFAULT '{}',
    confluence_score REAL DEFAULT 0,
    direction VARCHAR(10),
    analyzed_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_mtf_symbol ON multi_tf_analysis(symbol);
CREATE INDEX IF NOT EXISTS idx_mtf_analyzed ON multi_tf_analysis(analyzed_at DESC);

CREATE TABLE IF NOT EXISTS greeks_snapshots (
    id BIGSERIAL PRIMARY KEY,
    symbol VARCHAR(20) NOT NULL,
    strike REAL NOT NULL,
    option_type VARCHAR(2) NOT NULL,
    expiry DATE NOT NULL,
    spot REAL NOT NULL,
    delta REAL,
    gamma REAL,
    theta REAL,
    vega REAL,
    computed_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_greeks_symbol_expiry ON greeks_snapshots(symbol, expiry);
