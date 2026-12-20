# LVHub configuration

`config.Load` (in `internal/config`) builds the settings in this order, later wins:

1. Defaults in the code.
2. `config.yaml` in the working directory. If it exists but cannot be read, LVHub logs a warning and
   carries on with defaults and the environment.
3. Environment variables (secrets and a few switches; the list is in `config.Load`).

Secrets come only from the environment (`.env` locally, never committed; `.env.example` lists the
keys). See the README for what each key is for.

## `config.yaml` sections

| Section | What it sets |
| :--- | :--- |
| `strategies` | Strategies the `strategy_tester` agent runs (name, candle interval, sessions) |
| `risk` | `max_capital`, `max_per_position`, `max_positions`, `max_risk_per_trade`, `daily_loss_limit`. Enforced by the release gate and again at paper entry; frozen in `config/frozen_risk.json` |
| `server` | `port` (8080) |
| `realtime` | Quote feed and OI monitor settings |
| `smart_entry`, `smart_exit` | Entry filters and exit rules |
| `reports` | Daily and weekly report settings |
| `paper_trading` | `enabled`, `target_risk_multiple`, `max_concurrent_positions` (composer positions; frozen with the risk limits) |
| `composer`, `composer_automation` | Strategy composer and its generation, overfitting, rollback and cost-guard settings |
| `backfill` | Backfill defaults, including the LVTrade data path |
| `lvtrade_bridge` | `enabled`, `dry_run`: a ceiling on `LVTRADE_BRIDGE_ENABLED` / `LVTRADE_BRIDGE_DRY_RUN`. It can turn the bridge off or into dry run, never on |
| `agents` | `<name>.min_interval_minutes`: how long an agent's fresh report is reused (`news_sentiment`, `strategy_tester`) |
| `consensus` | `mode`: `equal` (live) or `scored`. Frozen with the risk limits |

## Changing a risk limit or the consensus mode

Edit `config.yaml`, then run `bin\lvhub.exe freeze-risk --reason "<why>"` (add
`--allow-looser-risk` for a higher value). Without that, a looser value stops LVHub from starting.
