CREATE TABLE IF NOT EXISTS backfill_jobs (
    id SERIAL PRIMARY KEY,
    job_type VARCHAR(50) NOT NULL,
    symbol VARCHAR(20),
    timeframe VARCHAR(20),
    period_start DATE NOT NULL,
    period_end DATE NOT NULL,
    status VARCHAR(20) DEFAULT 'pending',
    rows_fetched INTEGER DEFAULT 0,
    rows_stored INTEGER DEFAULT 0,
    last_checkpoint DATE,
    error_message TEXT,
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_backfill_status ON backfill_jobs(status);

CREATE TABLE IF NOT EXISTS historical_candles (
    id BIGSERIAL PRIMARY KEY,
    symbol VARCHAR(20) NOT NULL,
    timeframe VARCHAR(20) NOT NULL,
    bar_time TIMESTAMPTZ NOT NULL,
    open REAL NOT NULL,
    high REAL NOT NULL,
    low REAL NOT NULL,
    close REAL NOT NULL,
    volume BIGINT DEFAULT 0,
    UNIQUE(symbol, timeframe, bar_time)
);
CREATE INDEX IF NOT EXISTS idx_hcandles_symbol_time ON historical_candles(symbol, timeframe, bar_time DESC);

CREATE TABLE IF NOT EXISTS historical_option_eod (
    id BIGSERIAL PRIMARY KEY,
    trade_date DATE NOT NULL,
    symbol VARCHAR(20) NOT NULL,
    expiry DATE NOT NULL,
    strike REAL NOT NULL,
    option_type VARCHAR(2) NOT NULL,
    open REAL,
    high REAL,
    low REAL,
    close REAL,
    settle_price REAL,
    volume BIGINT DEFAULT 0,
    oi BIGINT DEFAULT 0,
    change_oi BIGINT DEFAULT 0,
    implied_vol REAL,
    UNIQUE(trade_date, symbol, expiry, strike, option_type)
);
CREATE INDEX IF NOT EXISTS idx_hopt_date ON historical_option_eod(trade_date DESC);
CREATE INDEX IF NOT EXISTS idx_hopt_symbol_expiry ON historical_option_eod(symbol, expiry);

CREATE TABLE IF NOT EXISTS historical_vix (
    trade_date DATE PRIMARY KEY,
    open REAL,
    high REAL,
    low REAL,
    close REAL NOT NULL
);

CREATE TABLE IF NOT EXISTS historical_sector_eod (
    id BIGSERIAL PRIMARY KEY,
    trade_date DATE NOT NULL,
    sector_name VARCHAR(50) NOT NULL,
    open REAL,
    high REAL,
    low REAL,
    close REAL NOT NULL,
    change_pct REAL,
    volume BIGINT,
    UNIQUE(trade_date, sector_name)
);
CREATE INDEX IF NOT EXISTS idx_hsector_date ON historical_sector_eod(trade_date DESC);
