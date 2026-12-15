CREATE TABLE IF NOT EXISTS risk_state (
    id SERIAL PRIMARY KEY,
    date DATE NOT NULL UNIQUE,
    starting_capital REAL NOT NULL,
    current_capital REAL NOT NULL,
    peak_capital REAL NOT NULL,
    drawdown_pct REAL DEFAULT 0,
    trades_count INTEGER DEFAULT 0,
    wins_count INTEGER DEFAULT 0,
    kill_switch_active BOOLEAN DEFAULT FALSE,
    kill_switch_reason TEXT,
    updated_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS daily_reports (
    id SERIAL PRIMARY KEY,
    report_date DATE NOT NULL UNIQUE,
    summary JSONB NOT NULL DEFAULT '{}',
    trades_data JSONB DEFAULT '[]',
    pnl REAL DEFAULT 0,
    generated_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS weekly_reports (
    id SERIAL PRIMARY KEY,
    week_start DATE NOT NULL,
    week_end DATE NOT NULL,
    summary JSONB NOT NULL DEFAULT '{}',
    pnl REAL DEFAULT 0,
    best_strategy VARCHAR(100),
    worst_strategy VARCHAR(100),
    generated_at TIMESTAMPTZ DEFAULT NOW()
);
