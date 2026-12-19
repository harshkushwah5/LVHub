-- options_chain_snapshots is the project's only option price history; dated exports read it by symbol and time.
CREATE INDEX IF NOT EXISTS idx_options_chain_symbol_captured ON options_chain_snapshots (symbol, captured_at);
