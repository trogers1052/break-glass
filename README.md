# break-glass

The **401(k) break-glass** — a deliberately rare, defensive market-regime monitor for the
Automox/Voya retirement account.

It is a **policy plane** that consumes the shared `market:context` (produced by
[`context-service`](../context-service)) and, per a declarative policy, escalates through
`GREEN → AMBER → RED → BLACK`, emitting a distinct, loud alert when the evidence says a *major*,
trend-reversing decline (not a routine dip) is underway — early enough to shift the 401(k) toward
its defensive sleeve.

It **advises only** — you execute every reallocation manually in the Voya portal. It fetches no
market data itself; all sensing is `context-service`'s job.

> Design spec: `research/voya-401k-breakglass-spec-2026-07.html` ·
> Architecture: sensor plane (`context-service`) → policy planes (`decision-engine` for swing,
> `break-glass` for retirement).

## Status — B1 scaffold

This is the service skeleton only: lifecycle (`Initialize/Start/Stop`), config loader, health
endpoint, Docker + multi-arch CI. **No policy evaluation yet.** Remaining backlog:

| Item | What |
|------|------|
| **B2** | Declarative policy YAML (state transitions + fund ladder) |
| **B3** | State-machine evaluator (reads `market:context`) |
| **B4** | State + audit persistence (Redis + Postgres) |
| **B5** | Alert emitter → distinct Telegram channel |
| **B6** | Scheduling (weekly Fri-close + daily crisis check) |
| **B7** | Backtest evaluator (2000/08/20/22) reading the same YAML |
| **B8** | Shadow mode ≥ 2 weeks before it alerts for real |

## Run

```sh
make test          # go vet + gofmt gate + go test -race
make build         # -> dist/break-glass
make run           # run locally (health on :8080)
make docker-build  # build the container image
```

## Configuration (env)

| Env | Default | Note |
|-----|---------|------|
| `REDIS_HOST` / `REDIS_PORT` | `localhost` / `6379` | source of `market:context` |
| `REDIS_CONTEXT_KEY` | `market:context` | key the state machine reads |
| `BREAKGLASS_PG_HOST` | *(empty → persistence off)* | set to enable the state-history audit trail |
| `POLICY_PATH` | `config/policy.yaml` | declarative policy (B2) |
| `BREAKGLASS_TELEGRAM_CHAT_ID` | *(empty)* | dedicated loud alert channel |
| `HEALTH_PORT` | `8080` | liveness endpoint |

## Placement

Runs on the **Pi** (control plane) — it guards capital, so it must not fail. Threshold tuning and
the historical backtest run on the **Mac** (research plane) and are promoted via shadow mode.
