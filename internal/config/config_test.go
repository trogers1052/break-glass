package config_test

import (
	"testing"

	"github.com/trogers1052/break-glass/internal/config"
)

func TestLoad_Defaults(t *testing.T) {
	c := config.Load()

	if c.ContextKey != "market:context" {
		t.Errorf("ContextKey default: got %q, want market:context", c.ContextKey)
	}
	if c.RedisPort != 6379 {
		t.Errorf("RedisPort default: got %d, want 6379", c.RedisPort)
	}
	if c.PolicyPath == "" {
		t.Error("PolicyPath should have a non-empty default")
	}
	if c.HealthPort != "8080" {
		t.Errorf("HealthPort default: got %q, want 8080", c.HealthPort)
	}
}

func TestBuildStateDSN_DisabledByDefault(t *testing.T) {
	// With BREAKGLASS_PG_HOST unset, state persistence must be disabled.
	if dsn := config.Load().StateDSN; dsn != "" {
		t.Errorf("StateDSN should be empty when BREAKGLASS_PG_HOST unset, got %q", dsn)
	}
}
