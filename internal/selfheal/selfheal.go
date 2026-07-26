// Package selfheal turns a stale liveness heartbeat into an automatic restart.
//
// break-glass beats its probe from an unconditional 30s scheduler tick, so a
// stale heartbeat unambiguously means "my own loop is wedged" (not "I'm starved
// of input" — break-glass has no input stream). When that happens the Guard
// pages Telegram and exits; `restart: unless-stopped` brings the process back.
//
// It is deliberately loud and rate-aware: every restart notifies, and a Redis
// counter escalates the message to a crash-loop hard-page once restarts exceed a
// limit within a rolling window — so a wedged-on-restart service can't churn
// silently and re-create the kind of blind spot this whole effort exists to kill.
package selfheal

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"
)

// Liveness is the subset of health.Probe the Guard needs.
type Liveness interface {
	Fresh() bool
}

// ChurnCounter records a restart and returns how many have occurred inside the
// rolling window. Implementations must be safe to call from a degraded process.
type ChurnCounter interface {
	Incr(ctx context.Context) (int, error)
}

// Options configures a Guard.
type Options struct {
	Name       string                                       // service name, for messages/keys (e.g. "break-glass")
	Probe      Liveness                                     // liveness heartbeat to watch
	Check      time.Duration                                // how often to test freshness (default 15s)
	ChurnLimit int                                          // restarts within the window before escalating (default 5)
	Emit       func(ctx context.Context, text string) error // alert sink (e.g. alert.EmitText)
	Churn      ChurnCounter                                 // optional; nil disables churn tracking
	exit       func(code int)                               // injectable for tests; default os.Exit
	emitWait   time.Duration                                // max time to spend delivering the page
}

// Guard watches a liveness probe and self-restarts on staleness.
type Guard struct{ o Options }

// New builds a Guard, applying defaults.
func New(o Options) *Guard {
	if o.Check <= 0 {
		o.Check = 15 * time.Second
	}
	if o.ChurnLimit <= 0 {
		o.ChurnLimit = 5
	}
	if o.exit == nil {
		o.exit = os.Exit
	}
	if o.emitWait <= 0 {
		o.emitWait = 5 * time.Second
	}
	return &Guard{o: o}
}

// Run polls the probe until ctx is cancelled or the probe goes stale. On
// staleness it records churn, pages, and exits(1). Run does not return normally
// after a self-heal — the process is replaced by the container runtime.
func (g *Guard) Run(ctx context.Context) {
	if g.o.Probe == nil || g.o.Emit == nil {
		log.Printf("selfheal: disabled (probe or emit not wired)")
		return
	}
	log.Printf("selfheal: guarding %s — check every %s, churn limit %d/window",
		g.o.Name, g.o.Check, g.o.ChurnLimit)

	ticker := time.NewTicker(g.o.Check)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if g.o.Probe.Fresh() {
				continue
			}
			g.heal(ctx)
			return
		}
	}
}

// heal is the self-restart action: count, page, exit.
func (g *Guard) heal(ctx context.Context) {
	count := 1
	if g.o.Churn != nil {
		if c, err := g.o.Churn.Incr(ctx); err != nil {
			log.Printf("selfheal: churn counter failed: %v", err)
		} else {
			count = c
		}
	}

	text, escalated := Message(g.o.Name, count, g.o.ChurnLimit)
	log.Printf("selfheal: heartbeat stale — %s (escalated=%t)", text, escalated)

	// Best-effort page with a bounded deadline so a hung Telegram never blocks
	// the restart. Use a fresh context — the parent may already be cancelled.
	emitCtx, cancel := context.WithTimeout(context.Background(), g.o.emitWait)
	defer cancel()
	if err := g.o.Emit(emitCtx, text); err != nil {
		log.Printf("selfheal: alert emit failed: %v", err)
	}

	g.o.exit(1)
}

// Message builds the restart notice. It escalates to a crash-loop hard-page once
// the restart count exceeds the limit within the window. Pure for testing.
func Message(name string, count, limit int) (text string, escalated bool) {
	if count > limit {
		return fmt.Sprintf("⛔ %s CRASH-LOOPING — self-restarted %d× within the window (limit %d). "+
			"Auto-restart is not recovering it; a human needs to look now.", name, count, limit), true
	}
	return fmt.Sprintf("♻️ %s self-restarted — liveness heartbeat went stale (its loop wedged); "+
		"restarting to recover. Restart %d/%d in the current window.", name, count, limit), false
}
