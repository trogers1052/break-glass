package store_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/trogers1052/break-glass/internal/store"
)

func TestNewHistoryStore_EmptyDSN_ReturnsNil(t *testing.T) {
	h, err := store.NewHistoryStore(context.Background(), "")
	if err != nil {
		t.Fatalf(`NewHistoryStore("") should not error, got %v`, err)
	}
	if h != nil {
		t.Error(`NewHistoryStore("") should return nil (audit disabled)`)
	}
}

func TestNilHistoryStore_AppendIsNoOp(t *testing.T) {
	var h *store.HistoryStore // nil
	if err := h.Append(context.Background(), store.Transition{NewState: "RED"}); err != nil {
		t.Errorf("nil Append should be a no-op, got %v", err)
	}
	h.Close() // must not panic
}

// Integration test — runs only when BREAKGLASS_IT_PG_DSN is set. Writes tagged
// rows (alert='_it_'), reads them back, and cleans up after itself.
func TestHistoryStore_AppendAndReadBack_Integration(t *testing.T) {
	dsn := os.Getenv("BREAKGLASS_IT_PG_DSN")
	if dsn == "" {
		t.Skip("set BREAKGLASS_IT_PG_DSN to run the Postgres integration test")
	}
	ctx := context.Background()

	h, err := store.NewHistoryStore(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer h.Close()

	cleanup := func() {
		if pool, err := pgxpool.New(ctx, dsn); err == nil {
			defer pool.Close()
			pool.Exec(ctx, `DELETE FROM breakglass_state_history WHERE alert = '_it_'`)
		}
	}
	cleanup()
	defer cleanup()

	tr := store.Transition{
		Time:       time.Now(),
		PrevState:  "GREEN",
		NewState:   "RED",
		Allocation: "red_1",
		Alert:      "_it_",
		Detail:     map[string]any{"firing": map[string][]string{"tier1_primary": {"sp500_below_200dma"}}},
	}
	if err := h.Append(ctx, tr); err != nil {
		t.Fatalf("append: %v", err)
	}

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("verify pool: %v", err)
	}
	defer pool.Close()
	var count int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM breakglass_state_history WHERE alert='_it_' AND new_state='RED'`).Scan(&count); err != nil {
		t.Fatalf("query: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 tagged row, got %d", count)
	}
}
