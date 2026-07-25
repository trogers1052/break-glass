// Package store persists break-glass runtime state: the evaluator carry-over
// state to Redis (so the service resumes across restarts) and an append-only
// audit trail of state transitions to Postgres.
package store

import (
	"context"
	"encoding/json"

	"github.com/redis/go-redis/v9"

	"github.com/trogers1052/break-glass/internal/evaluator"
)

// StateStore persists the evaluator carry-over state to Redis so the service
// resumes its position — including the RED persistence counters — after a
// restart, rather than resetting to GREEN.
type StateStore struct {
	client *redis.Client
	key    string
}

// NewStateStore creates a StateStore backed by client at key.
func NewStateStore(client *redis.Client, key string) *StateStore {
	return &StateStore{client: client, key: key}
}

// Save writes the current state.
func (s *StateStore) Save(ctx context.Context, st evaluator.State) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return s.client.Set(ctx, s.key, b, 0).Err()
}

// Load returns the saved state and true, or a zero state and false when none is
// stored yet (first run).
func (s *StateStore) Load(ctx context.Context) (evaluator.State, bool, error) {
	raw, err := s.client.Get(ctx, s.key).Bytes()
	if err == redis.Nil {
		return evaluator.State{}, false, nil
	}
	if err != nil {
		return evaluator.State{}, false, err
	}
	var st evaluator.State
	if err := json.Unmarshal(raw, &st); err != nil {
		return evaluator.State{}, false, err
	}
	return st, true, nil
}
