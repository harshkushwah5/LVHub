# LVHub Configuration Guide

LVHub resolves runtime settings using Pydantic validation with the following precedence (highest wins):

1. **Process Environment Variables** (`os.environ`)
2. **`.env` file** (local secrets, gitignored)
3. **`config/settings.yaml`** (committed non-secret defaults)
4. **Pydantic field defaults** in `src/config.py`

## `config/settings.yaml` Reference

| Key | Default | Description |
|---|---|---|
| `app_name` | `lvtrade-research` | Service identifier |
| `app_env` | `development` | `development` or `production` (enforces `X-API-Key` header in production) |
| `log_level` | `INFO` | Root logger level (`DEBUG`, `INFO`, `WARNING`, `ERROR`) |
| `lvhub_db_path` | `data/lvhub_research.db` | SQLite fallback path when `DATABASE_URL` is unset |
| `min_sample_size` | `20` | Gate 1 minimum sample size |
| `min_significance_p_value` | `0.05` | Gate 1 statistical significance threshold |
| `tavily_cache_ttl_seconds` | `300` | In-memory TTL cache duration for Tavily queries |
| `openai_model` | `gpt-4o-mini` | OpenAI model for summarization and sentiment classification |
| `polling_interval_seconds` | `60` | Scheduler polling interval |
| `historical_agent_enabled` | `true` | Toggle Historical Data Agent |
| `strategy_agent_enabled` | `true` | Toggle Strategy Testing Agent |

## Secret Environment Variables (`.env`)

Never commit `.env`. Use `.env.example` as a template:
- `DATABASE_URL`: PostgreSQL connection string (e.g., `postgresql://postgres:PASSWORD@localhost:5432/lvhub`)
- `TAVILY_API_KEY`: Tavily Search API key
- `OPENAI_API_KEY`: OpenAI API key
- `LVTRADE_DB_PATH`: Read-only path to LVTrade's SQLite database
- `BOT_SHARED_API_KEY`: Shared secret for `X-API-Key` in production
