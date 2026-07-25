// Package marketctx reads the market:context snapshot published by
// context-service from Redis and parses it into a generic map the policy
// evaluator can resolve dotted paths against.
package marketctx

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/redis/go-redis/v9"
)

// Reader fetches and parses market:context from Redis. It uses a client owned by
// the caller (shared with the state store), so it does not open or close the
// connection itself.
type Reader struct {
	client *redis.Client
	key    string
}

// NewReader creates a Reader for the market:context stored at key.
func NewReader(client *redis.Client, key string) *Reader {
	return &Reader{client: client, key: key}
}

// Read fetches and parses market:context into a generic map. Returns (nil, nil)
// when the key is absent (context-service has not published yet) — the caller
// treats that as "no decision this tick".
func (r *Reader) Read(ctx context.Context) (map[string]any, error) {
	raw, err := r.client.Get(ctx, r.key).Bytes()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", r.key, err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse market:context: %w", err)
	}
	return m, nil
}
