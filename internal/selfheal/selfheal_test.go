package selfheal

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// fakeProbe reports a controllable freshness.
type fakeProbe struct {
	mu    sync.Mutex
	fresh bool
}

func (p *fakeProbe) set(v bool) { p.mu.Lock(); p.fresh = v; p.mu.Unlock() }
func (p *fakeProbe) Fresh() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fresh
}

func TestMessage(t *testing.T) {
	within, esc := Message("break-glass", 3, 5)
	if esc {
		t.Errorf("count 3 <= limit 5 should not escalate")
	}
	if !strings.Contains(within, "♻️") || !strings.Contains(within, "3/5") {
		t.Errorf("unexpected within-limit message: %q", within)
	}

	over, esc := Message("break-glass", 6, 5)
	if !esc {
		t.Errorf("count 6 > limit 5 should escalate")
	}
	if !strings.Contains(over, "⛔") || !strings.Contains(over, "CRASH-LOOPING") {
		t.Errorf("unexpected escalated message: %q", over)
	}
}

func TestGuardExitsOnStale(t *testing.T) {
	probe := &fakeProbe{fresh: true}
	var gotCode int
	var gotText string
	done := make(chan struct{})

	g := New(Options{
		Name:       "break-glass",
		Probe:      probe,
		Check:      5 * time.Millisecond,
		ChurnLimit: 5,
		Emit: func(_ context.Context, text string) error {
			gotText = text
			return nil
		},
		exit: func(code int) { gotCode = code; close(done) },
	})

	go g.Run(context.Background())

	// Fresh for a few ticks: must not exit.
	time.Sleep(30 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("guard exited while probe was fresh")
	default:
	}

	// Go stale: guard must page and exit(1).
	probe.set(false)
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("guard did not exit after probe went stale")
	}
	if gotCode != 1 {
		t.Errorf("exit code = %d, want 1", gotCode)
	}
	if !strings.Contains(gotText, "self-restarted") {
		t.Errorf("expected a restart page, got %q", gotText)
	}
}

func TestGuardStopsOnContextCancel(t *testing.T) {
	probe := &fakeProbe{fresh: true}
	ctx, cancel := context.WithCancel(context.Background())
	exited := false
	g := New(Options{
		Name: "break-glass", Probe: probe, Check: 5 * time.Millisecond,
		Emit: func(context.Context, string) error { return nil },
		exit: func(int) { exited = true },
	})
	returned := make(chan struct{})
	go func() { g.Run(ctx); close(returned) }()
	cancel()
	select {
	case <-returned:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Run did not return on context cancel")
	}
	if exited {
		t.Errorf("guard should not exit on clean cancellation")
	}
}

func TestGuardDisabledWithoutWiring(t *testing.T) {
	// No probe/emit: Run returns immediately, never exits.
	exited := false
	g := New(Options{Name: "x", exit: func(int) { exited = true }})
	g.Run(context.Background())
	if exited {
		t.Errorf("guard exited despite being unwired")
	}
}

func TestGuardEscalatesViaChurn(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer mr.Close()
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	churn := NewRedisChurn(rdb, "autoheal:break-glass:restarts", time.Hour)

	// Pre-load 5 prior restarts so the next one is the 6th → escalation.
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if _, err := churn.Incr(ctx); err != nil {
			t.Fatalf("preload incr: %v", err)
		}
	}

	probe := &fakeProbe{fresh: false}
	var gotText string
	done := make(chan struct{})
	g := New(Options{
		Name: "break-glass", Probe: probe, Check: 5 * time.Millisecond, ChurnLimit: 5,
		Churn: churn,
		Emit:  func(_ context.Context, text string) error { gotText = text; return nil },
		exit:  func(int) { close(done) },
	})
	go g.Run(ctx)
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("guard did not exit")
	}
	if !strings.Contains(gotText, "CRASH-LOOPING") {
		t.Errorf("6th restart should escalate, got %q", gotText)
	}
}

func TestRedisChurnRollingCount(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer mr.Close()
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	// Redis EXPIRE has 1s granularity, so the window must be whole seconds.
	churn := NewRedisChurn(rdb, "k", 2*time.Second)
	ctx := context.Background()

	for want := 1; want <= 3; want++ {
		got, err := churn.Incr(ctx)
		if err != nil {
			t.Fatalf("incr: %v", err)
		}
		if got != want {
			t.Errorf("count = %d, want %d", got, want)
		}
	}
	// After the window expires, the count resets.
	mr.FastForward(3 * time.Second)
	got, err := churn.Incr(ctx)
	if err != nil {
		t.Fatalf("incr after expiry: %v", err)
	}
	if got != 1 {
		t.Errorf("count after window expiry = %d, want 1", got)
	}
}

// guard against an accidental error-swallowing regression in Incr.
func TestRedisChurnPropagatesError(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	mr.Close() // force a connection error
	if _, err := NewRedisChurn(rdb, "k", time.Hour).Incr(context.Background()); err == nil || errors.Is(err, redis.Nil) {
		t.Errorf("expected a connection error, got %v", err)
	}
}
