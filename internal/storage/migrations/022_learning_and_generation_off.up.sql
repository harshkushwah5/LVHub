-- Closed paper positions already fed to the learning statistics, so each counts once.
CREATE TABLE IF NOT EXISTS learning_consumed_positions (
    position_id INTEGER PRIMARY KEY REFERENCES paper_positions(id) ON DELETE CASCADE,
    consumed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Scheduled strategy generation is off by default. On-demand generation (API, Telegram) is unchanged.
ALTER TABLE composer_controls ALTER COLUMN auto_generation_enabled SET DEFAULT FALSE;

-- Turn the existing row off unless a person last changed it (every human path sets updated_by).
UPDATE composer_controls
   SET auto_generation_enabled = FALSE,
       paused_at = NOW(),
       paused_reason = 'scheduled generation off until the base loop has two clean weeks (2026-12-20)',
       updated_by = 'migration:022',
       updated_at = NOW()
 WHERE id = 1 AND COALESCE(updated_by, '') = '';
