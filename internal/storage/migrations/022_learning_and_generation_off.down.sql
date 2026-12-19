UPDATE composer_controls
   SET auto_generation_enabled = TRUE, paused_at = NULL, paused_reason = NULL, updated_by = NULL, updated_at = NOW()
 WHERE id = 1 AND updated_by = 'migration:022';
ALTER TABLE composer_controls ALTER COLUMN auto_generation_enabled SET DEFAULT TRUE;
DROP TABLE IF EXISTS learning_consumed_positions;
