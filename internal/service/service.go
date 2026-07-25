// Package service wires the break-glass orchestrator: it reads market:context
// from Redis, runs the policy evaluator, persists the carry-over state (so it
// resumes across restarts), and records state transitions to a Postgres audit
// trail.
//
// B4 adds persistence + audit. Alerting (B5) and the real weekly-close/daily-
// crisis schedule (B6) land next; for now the loop ticks on a fixed interval.
package service

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/trogers1052/break-glass/internal/alert"
	"github.com/trogers1052/break-glass/internal/config"
	"github.com/trogers1052/break-glass/internal/evaluator"
	"github.com/trogers1052/break-glass/internal/marketctx"
	"github.com/trogers1052/break-glass/internal/policy"
	"github.com/trogers1052/break-glass/internal/store"
)

// evalInterval is the B3/B4 placeholder cadence; B6 replaces it with a proper
// weekly-close (+ daily crisis) schedule.
const evalInterval = 60 * time.Second

// Service is the break-glass orchestrator.
type Service struct {
	cfg     *config.Config
	policy  *policy.Policy
	redis   *redis.Client
	reader  *marketctx.Reader
	states  *store.StateStore
	history *store.HistoryStore
	alerter alert.Emitter
	state   evaluator.State
}

// New creates a break-glass Service.
func New(cfg *config.Config) *Service {
	return &Service{cfg: cfg, state: evaluator.State{Name: evaluator.StateGreen}}
}

// Initialize loads the policy, connects Redis, resumes prior state, and opens
// the (optional) Postgres audit trail.
func (s *Service) Initialize(ctx context.Context) error {
	p, err := policy.Load(s.cfg.PolicyPath)
	if err != nil {
		return fmt.Errorf("load policy: %w", err)
	}
	s.policy = p

	s.redis = redis.NewClient(&redis.Options{
		Addr:     fmt.Sprintf("%s:%d", s.cfg.RedisHost, s.cfg.RedisPort),
		Password: s.cfg.RedisPassword,
		DB:       s.cfg.RedisDB,
	})
	if err := s.redis.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("connect redis: %w", err)
	}

	s.reader = marketctx.NewReader(s.redis, s.cfg.ContextKey)
	s.states = store.NewStateStore(s.redis, s.cfg.StateKey)

	// Resume prior state so restarts don't reset RED persistence counters.
	if st, ok, err := s.states.Load(ctx); err != nil {
		log.Printf("warning: could not load prior state: %v", err)
	} else if ok {
		s.state = st
		log.Printf("resumed prior state: %s (pending=%s/%d)", st.Name, st.PendingName, st.PendingCloses)
	}

	// Optional Postgres audit trail.
	if s.cfg.StateDSN != "" {
		h, err := store.NewHistoryStore(ctx, s.cfg.StateDSN)
		if err != nil {
			log.Printf("warning: state-history audit disabled: %v", err)
		} else {
			s.history = h
			log.Println("state-history: connected to Postgres")
		}
	} else {
		log.Println("BREAKGLASS_PG_HOST not set — state-history audit disabled")
	}

	// Alert emitter — Telegram when configured, log-only otherwise (shadow-safe).
	s.alerter = alert.New(s.cfg.TelegramBotToken, s.cfg.TelegramChatID)
	if _, logOnly := s.alerter.(alert.LogEmitter); logOnly {
		log.Println("alerts: log-only (Telegram not configured)")
	} else {
		log.Println("alerts: Telegram channel configured")
	}

	log.Printf("break-glass initialized — policy=%s (%d states), context_key=%s, state_key=%s",
		s.cfg.PolicyPath, len(p.States), s.cfg.ContextKey, s.cfg.StateKey)
	return nil
}

// Start runs the evaluation loop until ctx is cancelled.
func (s *Service) Start(ctx context.Context) error {
	log.Printf("break-glass started — evaluating every %s (B6 replaces with cron)", evalInterval)

	ticker := time.NewTicker(evalInterval)
	defer ticker.Stop()

	s.evaluateOnce(ctx) // evaluate immediately on startup
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			s.evaluateOnce(ctx)
		}
	}
}

// evaluateOnce reads market:context, runs one evaluation, persists the state,
// and records an audit row on a state change.
func (s *Service) evaluateOnce(ctx context.Context) {
	mc, err := s.reader.Read(ctx)
	if err != nil {
		log.Printf("read market:context failed: %v", err)
		return
	}
	if mc == nil {
		log.Printf("no market:context published yet — skipping evaluation")
		return
	}

	prev := s.state.Name
	dec, next := evaluator.Evaluate(mc, s.policy, s.state)
	s.state = next

	// Persist carry-over state every tick (keeps persistence counters across restarts).
	if err := s.states.Save(ctx, s.state); err != nil {
		log.Printf("state save failed: %v", err)
	}

	if dec.Changed {
		log.Printf("STATE CHANGE -> %s [alert=%s] target=%s | %v",
			dec.State, dec.Alert, dec.AllocationName, dec.Reasons)
		if err := s.history.Append(ctx, store.Transition{
			Time:       time.Now(),
			PrevState:  prev,
			NewState:   dec.State,
			Allocation: dec.AllocationName,
			Alert:      dec.Alert,
			Detail:     map[string]any{"firing": dec.Firing, "crisis": dec.Crisis, "reasons": dec.Reasons},
		}); err != nil {
			log.Printf("audit append failed: %v", err)
		}

		// Emit an alert on any non-GREEN transition (info for AMBER, loud for RED/BLACK).
		if dec.Alert != "none" {
			if err := s.alerter.Emit(ctx, alert.Message{
				Level:      dec.Alert,
				State:      dec.State,
				PrevState:  prev,
				Allocation: dec.AllocationName,
				Weights:    dec.Allocation,
				Firing:     dec.Firing,
				Crisis:     dec.Crisis,
				Reasons:    dec.Reasons,
			}); err != nil {
				log.Printf("alert emit failed: %v", err)
			}
		}
	} else {
		log.Printf("state=%s target=%s | %v", dec.State, dec.AllocationName, dec.Reasons)
	}
}

// Stop gracefully shuts down the service.
func (s *Service) Stop() {
	if s.history != nil {
		s.history.Close()
	}
	if s.redis != nil {
		_ = s.redis.Close()
	}
	log.Println("break-glass stopped")
}
