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
main Pi compose.

**Alerts:** the compose prefers a dedicated `BREAKGLASS_TELEGRAM_*` channel and, if that's unset,
falls back to the platform's canonical `TELEGRAM_BOT_TOKEN`/`TELEGRAM_CHAT_ID` — so deploying **with
`--env-file`** makes both state alerts and self-heal notices **loud** on the main ops channel.
Deploy **without** `--env-file` (all three empty) to stay log-only.

**Self-heal (autoheal):** an in-process guard pages and `exit(1)`s if the scheduler heartbeat goes
stale (its loop wedged), and `restart: unless-stopped` recovers it. Every restart notifies; a Redis
counter (`autoheal:break-glass:restarts`, 1h window) escalates to a crash-loop hard-page after
`SELFHEAL_CHURN_LIMIT` (default 5) restarts. Disable with `SELFHEAL_ENABLED=false`. This is safe
here because break-glass beats its probe from an unconditional 30s tick, so "stale" means *its own
loop died* — never mere input starvation.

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

Deploying with `--env-file` already routes alerts to the **canonical** ops channel (see Alerts,
above). To move break-glass to its **own** channel instead:

1. Create a dedicated Telegram bot + channel (separate from the swing-platform alerts).
2. Add to `~/Projects/.env`: `BREAKGLASS_TELEGRAM_BOT_TOKEN=…` and `BREAKGLASS_TELEGRAM_CHAT_ID=…`
   — these take precedence over the canonical fallback automatically.
3. Re-up: `docker compose -f deploy/docker-compose.shadow.yml --env-file /home/tsrjr426/Projects/.env up -d`.

## Rollback

```sh
docker compose -f deploy/docker-compose.shadow.yml down
```

Removing the container is zero-impact — `break-glass` only *reads* `market:context` and *appends*
to its own history table; it touches nothing else in the stack.
