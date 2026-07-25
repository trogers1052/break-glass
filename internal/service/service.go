// Package service wires the break-glass orchestrator: it reads market:context
// from Redis, runs the policy evaluator, and (in later items) persists state and
// emits alerts.
//
// B3 wires the read → evaluate → log loop end to end. State persistence (B4),
// alerting (B5), and the real weekly-close/daily-crisis schedule (B6) land next;
// for now the loop ticks on a fixed interval and keeps state in memory.
package service

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/trogers1052/break-glass/internal/config"
	"github.com/trogers1052/break-glass/internal/evaluator"
	"github.com/trogers1052/break-glass/internal/marketctx"
	"github.com/trogers1052/break-glass/internal/policy"
)

// evalInterval is the B3 placeholder cadence; B6 replaces it with a proper
// weekly-close (+ daily crisis) schedule.
const evalInterval = 60 * time.Second

// Service is the break-glass orchestrator.
type Service struct {
	cfg    *config.Config
	policy *policy.Policy
	reader *marketctx.Reader
	state  evaluator.State
}

// New creates a break-glass Service.
func New(cfg *config.Config) *Service {
	return &Service{cfg: cfg, state: evaluator.State{Name: evaluator.StateGreen}}
}

// Initialize loads the policy and connects to Redis.
func (s *Service) Initialize(ctx context.Context) error {
	p, err := policy.Load(s.cfg.PolicyPath)
	if err != nil {
		return fmt.Errorf("load policy: %w", err)
	}
	s.policy = p

	s.reader = marketctx.NewReader(
		fmt.Sprintf("%s:%d", s.cfg.RedisHost, s.cfg.RedisPort),
		s.cfg.RedisPassword, s.cfg.RedisDB, s.cfg.ContextKey,
	)
	if err := s.reader.Ping(ctx); err != nil {
		return fmt.Errorf("connect redis: %w", err)
	}

	log.Printf("break-glass initialized — policy=%s (%d states), context_key=%s, state_persistence=%t",
		s.cfg.PolicyPath, len(p.States), s.cfg.ContextKey, s.cfg.StateDSN != "")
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

// evaluateOnce reads market:context and runs one policy evaluation, logging the
// decision. B4 will persist the state + audit trail; B5 will emit the alert.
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

	dec, next := evaluator.Evaluate(mc, s.policy, s.state)
	s.state = next

	if dec.Changed {
		log.Printf("STATE CHANGE -> %s [alert=%s] target=%s | %v",
			dec.State, dec.Alert, dec.AllocationName, dec.Reasons)
	} else {
		log.Printf("state=%s target=%s | %v", dec.State, dec.AllocationName, dec.Reasons)
	}
}

// Stop gracefully shuts down the service.
func (s *Service) Stop() {
	if s.reader != nil {
		_ = s.reader.Close()
	}
	log.Println("break-glass stopped")
}
