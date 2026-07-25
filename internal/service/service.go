// Package service wires the break-glass orchestrator.
//
// This is the B1 scaffold: it stands up the service lifecycle
// (Initialize/Start/Stop) with no policy logic yet. The market:context consumer,
// the GREEN/AMBER/RED/BLACK state machine, state persistence, and alerting land
// in later backlog items (B2 policy YAML, B3 evaluator, B4 persistence, B5
// alerts, B6 scheduling).
package service

import (
	"context"
	"log"

	"github.com/trogers1052/break-glass/internal/config"
)

// Service is the break-glass orchestrator.
type Service struct {
	cfg *config.Config
}

// New creates a break-glass Service.
func New(cfg *config.Config) *Service {
	return &Service{cfg: cfg}
}

// Initialize sets up connections. Scaffold: nothing to connect yet.
func (s *Service) Initialize(ctx context.Context) error {
	log.Printf("break-glass initialized (scaffold) — context_key=%s policy=%s state_persistence=%t",
		s.cfg.ContextKey, s.cfg.PolicyPath, s.cfg.StateDSN != "")
	return nil
}

// Start runs the service until ctx is cancelled. Scaffold: idle until shutdown.
func (s *Service) Start(ctx context.Context) error {
	log.Println("break-glass started (scaffold) — no policy evaluation yet")
	<-ctx.Done()
	return nil
}

// Stop gracefully shuts down the service.
func (s *Service) Stop() {
	log.Println("break-glass stopped")
}
