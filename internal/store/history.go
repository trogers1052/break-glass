package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Transition is one state-machine change to record in the audit trail.
type Transition struct {
	Time       time.Time
	PrevState  string
	NewState   string
	Allocation string
	Alert      string
	Detail     any // firing signals, crisis, reasons — stored as jsonb
}

// HistoryStore appends break-glass state transitions to Postgres for an
// immutable audit trail. Permissive: a nil *HistoryStore (empty DSN) no-ops on
// every method, so a missing or unreachable database never blocks evaluation.
type HistoryStore struct {
	pool *pgxpool.Pool
}

const historySchema = `
CREATE TABLE IF NOT EXISTS breakglass_state_history (
    time       timestamptz NOT NULL,
    prev_state text,
    new_state  text NOT NULL,
    allocation text,
    alert      text,
    detail     jsonb
);
CREATE INDEX IF NOT EXISTS breakglass_state_history_time_idx
    ON breakglass_state_history (time DESC);`

// NewHistoryStore connects to Postgres using dsn and ensures the schema exists.
// Returns (nil, nil) when dsn is empty (audit disabled).
func NewHistoryStore(ctx context.Context, dsn string) (*HistoryStore, error) {
	if dsn == "" {
		return nil, nil
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	if _, err := pool.Exec(ctx, historySchema); err != nil {
		pool.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	return &HistoryStore{pool: pool}, nil
}

// Append records one transition. No-op on a nil store.
func (h *HistoryStore) Append(ctx context.Context, t Transition) error {
	if h == nil || h.pool == nil {
		return nil
	}
	var detail []byte
	if t.Detail != nil {
		b, err := json.Marshal(t.Detail)
		if err != nil {
			return err
		}
		detail = b
	}
	_, err := h.pool.Exec(ctx,
		`INSERT INTO breakglass_state_history (time, prev_state, new_state, allocation, alert, detail)
		 VALUES ($1,$2,$3,$4,$5,$6)`,
		t.Time, t.PrevState, t.NewState, t.Allocation, t.Alert, detail)
	return err
}

// Close releases the pool. Safe on a nil store.
func (h *HistoryStore) Close() {
	if h != nil && h.pool != nil {
		h.pool.Close()
	}
}
