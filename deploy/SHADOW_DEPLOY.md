# B8 — Shadow deployment runbook

Run `break-glass` on the Pi in **shadow mode** for ≥2 weeks — computing states from live
`market:context`, keeping a Postgres audit trail, but **alerting only to the log** — to confirm it
behaves sensibly on real data before it's allowed to send a Telegram alert.

This is the "shadow before production" gate from the architecture: *learning in shadow mode before
production; capital preservation prioritised above optimisation.*

## Prerequisites

- `context-service` is running on the Pi and publishing `market:context` to redis (it is — this is
  the C1–C11 sensor plane).
- The `ghcr.io/trogers1052/break-glass:latest` image is built (CI builds + pushes it on every merge
  to `main`; it's public).
- `~/Projects/.env` on the Pi has `REDIS_PASSWORD` and `POSTGRES_*` (it does).

## Deploy (from the Pi)

```sh
# get the overlay compose onto the Pi (clone or scp the repo's deploy/ dir), then:
docker pull ghcr.io/trogers1052/break-glass:latest
docker compose -f deploy/docker-compose.shadow.yml \
    --env-file /home/tsrjr426/Projects/.env up -d
```

The overlay joins the existing `projects_trading-network` (external) — it does **not** modify the
main Pi compose. Telegram is intentionally unconfigured → **log-only**.

## Observe

```sh
# lifecycle + per-evaluation decisions
docker logs -f break-glass
```

Expect on startup:

```
alerts: log-only (Telegram not configured)
state-history: connected to Postgres
break-glass started — weekly eval Friday 16:15 (America/New_York), daily crisis check 16:30
state=GREEN target=green | [tier1=0 tier2=0 tier3=0 crisis=false buffer=false]
```

If `context-service` hasn't published yet you'll see `no market:context published yet — skipping`.

The audit trail (only rows on a state *change*):

```sh
docker exec trading-db psql -U trader -d trading_platform \
  -c "SELECT time, prev_state, new_state, allocation, alert FROM breakglass_state_history ORDER BY time DESC LIMIT 20;"
```

A would-be alert appears in the log as `[ALERT LOUD] (log-only; no Telegram configured)` with the
full message (state, firing signals, target Voya weights).

## Promotion criteria (before going live)

Run ≥2 weeks and confirm:

- **Sane resting state** — GREEN in calm markets; no spurious RED/BLACK flapping.
- **Signals resolve** — the per-evaluation log shows non-zero tiers only when the market is
  actually stressed; `no market:context` never persists (context-service is healthy).
- **State survives a restart** — `docker restart break-glass`; it logs `resumed prior state: …`.
- **Audit rows look right** on any transition (correct prev/new/allocation).

## Go live

Only after the above:

1. Create a **dedicated** Telegram bot + channel (separate from the swing-platform alerts).
2. Add to `~/Projects/.env`: `BREAKGLASS_TELEGRAM_BOT_TOKEN=…` and `BREAKGLASS_TELEGRAM_CHAT_ID=…`.
3. Uncomment those two lines in `docker-compose.shadow.yml`, then:
   ```sh
   docker compose -f deploy/docker-compose.shadow.yml --env-file /home/tsrjr426/Projects/.env up -d
   ```
   Startup should now log `alerts: Telegram channel configured`.

## Rollback

```sh
docker compose -f deploy/docker-compose.shadow.yml down
```

Removing the container is zero-impact — `break-glass` only *reads* `market:context` and *appends*
to its own history table; it touches nothing else in the stack.
