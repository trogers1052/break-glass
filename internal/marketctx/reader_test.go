package marketctx_test

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/trogers1052/break-glass/internal/marketctx"
)

func TestReader_ReadsAndParses(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.Set("market:context", `{"regime":"BULL","sp500_trend":{"above_200":true,"vs_sma_200":8.0}}`)

	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer client.Close()
	r := marketctx.NewReader(client, "market:context")

	m, err := r.Read(context.Background())
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if m["regime"] != "BULL" {
		t.Errorf("regime: got %v, want BULL", m["regime"])
	}
	sp, ok := m["sp500_trend"].(map[string]any)
	if !ok || sp["above_200"] != true {
		t.Errorf("sp500_trend.above_200 not parsed: %v", m["sp500_trend"])
	}
}

func TestReader_AbsentKey_ReturnsNil(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer client.Close()
	r := marketctx.NewReader(client, "market:context")

	m, err := r.Read(context.Background())
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if m != nil {
		t.Errorf("expected nil map when key absent, got %v", m)
	}
}
