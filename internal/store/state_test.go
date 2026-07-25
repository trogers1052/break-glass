package store_test

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/trogers1052/break-glass/internal/evaluator"
	"github.com/trogers1052/break-glass/internal/store"
)

func TestStateStore_LoadAbsent_ReturnsFalse(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer client.Close()
	ss := store.NewStateStore(client, "breakglass:state")

	_, ok, err := ss.Load(context.Background())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if ok {
		t.Error("expected ok=false when no state stored")
	}
}

func TestStateStore_SaveLoad_RoundTrip(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer client.Close()
	ss := store.NewStateStore(client, "breakglass:state")
	ctx := context.Background()

	want := evaluator.State{Name: evaluator.StateRed, PendingName: evaluator.StateRed, PendingCloses: 2}
	if err := ss.Save(ctx, want); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, ok, err := ss.Load(ctx)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !ok {
		t.Fatal("expected ok=true after save")
	}
	if got != want {
		t.Errorf("round-trip mismatch: got %+v, want %+v", got, want)
	}
}
