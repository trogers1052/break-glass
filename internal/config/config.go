package config

import (
	"fmt"

	"github.com/trogers1052/trading-go-commons/env"
)

// Config holds all configuration for the break-glass service.
//
// The break-glass is the 401(k) defensive monitor: it consumes the shared
// market:context (produced by context-service) and, per a declarative policy,
// escalates GREEN → AMBER → RED → BLACK and emits a distinct, loud alert. This
// is the B1 scaffold — the fields below define the seams; the consumer, state
// machine, persistence, and alerting land in later backlog items (B2–B8).
type Config struct {
	// Redis — source of the market:context snapshot the state machine consumes.
	RedisHost     string
	RedisPort     int
	RedisPassword string
	RedisDB       int
	ContextKey    string // market:context (read)
	StateKey      string // breakglass:state (read/write)

	// PostgreSQL — break-glass state history (optional). Empty StateDSN disables
	// persistence; the service still evaluates and alerts, just without an audit
	// trail. Opt-in via BREAKGLASS_PG_HOST.
	StateDSN string

	// PolicyPath — the declarative state-machine + fund-ladder YAML (B2).
	PolicyPath string

	// Telegram alerting — the dedicated, loud break-glass channel, kept separate
	// from routine swing-platform alerts. Both empty = log-only (shadow-safe).
	TelegramBotToken string
	TelegramChatID   string

	// Scheduling (B6). The weekly full evaluation runs on WeeklyEvalDay at
	// WeeklyEvalTime; the daily intra-week crisis check runs at DailyCrisisTime.
	// Times are HH:MM in EvalTimezone.
	EvalTimezone    string
	WeeklyEvalDay   string
	WeeklyEvalTime  string
	DailyCrisisTime string

	// HealthPort — liveness/readiness endpoint.
	HealthPort string

	// Self-heal (autoheal): when the liveness heartbeat goes stale the process
	// pages Telegram and exits(1) so `restart: unless-stopped` recovers it.
	SelfHealEnabled      bool
	SelfHealCheckSeconds int // freshness poll cadence
	SelfHealChurnLimit   int // restarts within the window before escalating
	SelfHealChurnMinutes int // rolling window for the churn count
	SelfHealChurnKey     string

	LogLevel string
}

// Load creates a Config from environment variables (env > default).
func Load() *Config {
	return &Config{
		RedisHost:     env.String("REDIS_HOST", "localhost"),
		RedisPort:     env.Int("REDIS_PORT", 6379),
		RedisPassword: env.String("REDIS_PASSWORD", ""),
		RedisDB:       env.Int("REDIS_DB", 0),
		ContextKey:    env.String("REDIS_CONTEXT_KEY", "market:context"),
		StateKey:      env.String("REDIS_STATE_KEY", "breakglass:state"),

		StateDSN:   buildStateDSN(),
		PolicyPath: env.String("POLICY_PATH", "config/policy.yaml"),

		TelegramBotToken: env.String("BREAKGLASS_TELEGRAM_BOT_TOKEN", ""),
		TelegramChatID:   env.String("BREAKGLASS_TELEGRAM_CHAT_ID", ""),

		EvalTimezone:    env.String("EVAL_TIMEZONE", "America/New_York"),
		WeeklyEvalDay:   env.String("WEEKLY_EVAL_DAY", "Friday"),
		WeeklyEvalTime:  env.String("WEEKLY_EVAL_TIME", "16:15"),
		DailyCrisisTime: env.String("DAILY_CRISIS_TIME", "16:30"),

		HealthPort: env.String("HEALTH_PORT", "8080"),

		SelfHealEnabled:      env.Bool("SELFHEAL_ENABLED", true),
		SelfHealCheckSeconds: env.Int("SELFHEAL_CHECK_SECONDS", 15),
		SelfHealChurnLimit:   env.Int("SELFHEAL_CHURN_LIMIT", 5),
		SelfHealChurnMinutes: env.Int("SELFHEAL_CHURN_WINDOW_MINUTES", 60),
		SelfHealChurnKey:     env.String("SELFHEAL_CHURN_KEY", "autoheal:break-glass:restarts"),

		LogLevel: env.String("LOG_LEVEL", "info"),
	}
}

// buildStateDSN assembles a pgx keyword/value DSN from BREAKGLASS_PG_* env vars.
// Returns "" when BREAKGLASS_PG_HOST is unset (state persistence disabled).
// Keyword/value form avoids URL-encoding issues with special characters in the
// password.
func buildStateDSN() string {
	host := env.String("BREAKGLASS_PG_HOST", "")
	if host == "" {
		return ""
	}
	return fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		host,
		env.Int("BREAKGLASS_PG_PORT", 5432),
		env.String("BREAKGLASS_PG_USER", "trader"),
		env.String("BREAKGLASS_PG_PASSWORD", ""),
		env.String("BREAKGLASS_PG_DB", "trading_platform"),
		env.String("BREAKGLASS_PG_SSLMODE", "disable"),
	)
}
