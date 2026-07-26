package evaluator_test

import (
	"testing"

	"github.com/trogers1052/break-glass/internal/evaluator"
	"github.com/trogers1052/break-glass/internal/policy"
)

func loadPolicy(t *testing.T) *policy.Policy {
	t.Helper()
	p, err := policy.Load("../../config/policy.yaml")
	if err != nil {
		t.Fatalf("load policy: %v", err)
	}
	return p
}

// ctxMap builds a market:context-shaped map. JSON numbers are float64, so tests
// use float64 to mirror what the Redis reader produces.
func ctxMap(above200 bool, cross string, vs200 float64, hy, ig, vixLevel, vixTerm, curve string, sahm bool, breadth float64, tempDir string) map[string]any {
	return map[string]any{
		"sp500_trend": map[string]any{
			"above_200":   above200,
			"cross_state": cross,
			"vs_sma_200":  vs200,
		},
		"macro_signals": map[string]any{
			"hy_level":       hy,
			"ig_level":       ig,
			"vix_level":      vixLevel,
			"vix_term_state": vixTerm,
			"curve_state":    curve,
			"sahm_triggered": sahm,
		},
		"breadth":             map[string]any{"pct_above_200": breadth},
		"capital_temperature": map[string]any{"direction": tempDir},
	}
}

func TestEvaluate_Green_CleanUptrend(t *testing.T) {
	p := loadPolicy(t)
	ctx := ctxMap(true, "GOLDEN", 8.0, "NORMAL", "NORMAL", "NORMAL", "CONTANGO", "NORMAL", false, 70, "STABLE")
	dec, _ := evaluator.Evaluate(ctx, p, evaluator.State{Name: evaluator.StateGreen})
	if dec.State != evaluator.StateGreen {
		t.Errorf("state: got %s, want GREEN (%v)", dec.State, dec.Reasons)
	}
	if dec.AllocationName != "green" {
		t.Errorf("allocation: got %s, want green", dec.AllocationName)
	}
	if dec.Alert != "none" {
		t.Errorf("alert: got %s, want none", dec.Alert)
	}
}

func TestEvaluate_Amber_WithinBuffer(t *testing.T) {
	p := loadPolicy(t)
	ctx := ctxMap(true, "GOLDEN", 1.5, "NORMAL", "NORMAL", "NORMAL", "CONTANGO", "NORMAL", false, 70, "STABLE")
	dec, _ := evaluator.Evaluate(ctx, p, evaluator.State{Name: evaluator.StateGreen})
	if dec.State != evaluator.StateAmber {
		t.Errorf("state: got %s, want AMBER within buffer (%v)", dec.State, dec.Reasons)
	}
}

func TestEvaluate_Amber_StressWithTrendIntact(t *testing.T) {
	p := loadPolicy(t)
	// Above the 200-day, but HY credit is stressed → watch, not break-glass.
	ctx := ctxMap(true, "GOLDEN", 8.0, "WIDE", "NORMAL", "NORMAL", "CONTANGO", "NORMAL", false, 70, "STABLE")
	dec, _ := evaluator.Evaluate(ctx, p, evaluator.State{Name: evaluator.StateGreen})
	if dec.State != evaluator.StateAmber {
		t.Errorf("state: got %s, want AMBER (%v)", dec.State, dec.Reasons)
	}
}

func TestEvaluate_Red_RequiresPersistence(t *testing.T) {
	p := loadPolicy(t)
	// Trend broken (below 200 + death cross) AND credit stress → RED, but only
	// after `persistence_closes` consecutive weekly closes.
	ctx := ctxMap(false, "DEATH", -3.0, "WIDE", "WIDE", "NORMAL", "CONTANGO", "NORMAL", false, 45, "STABLE")
	persist := p.Evaluation.PersistenceCloses

	st := evaluator.State{Name: evaluator.StateGreen}
	var dec evaluator.Decision
	for i := 1; i < persist; i++ { // the first persist-1 closes hold at AMBER
		dec, st = evaluator.Evaluate(ctx, p, st)
		if dec.State == evaluator.StateRed {
			t.Fatalf("close %d should not be RED yet (persistence=%d)", i, persist)
		}
		if dec.State != evaluator.StateAmber {
			t.Errorf("close %d should hold at AMBER, got %s", i, dec.State)
		}
	}

	dec, _ = evaluator.Evaluate(ctx, p, st) // the persist-th close confirms RED
	if dec.State != evaluator.StateRed {
		t.Errorf("close %d should confirm RED, got %s (%v)", persist, dec.State, dec.Reasons)
	}
	if dec.AllocationName != "red_1" {
		t.Errorf("RED allocation: got %s, want red_1", dec.AllocationName)
	}
	if dec.Alert != "loud" {
		t.Errorf("RED alert: got %s, want loud", dec.Alert)
	}
}

func TestEvaluate_Black_CrisisFiresImmediately(t *testing.T) {
	p := loadPolicy(t)
	// Broken trend + HY CRISIS → BLACK without waiting for persistence.
	ctx := ctxMap(false, "DEATH", -5.0, "CRISIS", "CRISIS", "CRISIS", "BACKWARDATION", "NORMAL", true, 20, "HEATING")
	dec, _ := evaluator.Evaluate(ctx, p, evaluator.State{Name: evaluator.StateGreen})
	if dec.State != evaluator.StateBlack {
		t.Errorf("state: got %s, want BLACK immediately (%v)", dec.State, dec.Reasons)
	}
	if dec.AllocationName != "red_2" {
		t.Errorf("BLACK allocation: got %s, want red_2", dec.AllocationName)
	}
	if len(dec.Crisis) == 0 {
		t.Error("expected crisis signals to be recorded")
	}
}

func TestEvaluate_RedEscalatesToRed2_OnDeepMacroAgreement(t *testing.T) {
	p := loadPolicy(t)
	// RED condition + >=2 Tier-3 (curve un-inverting, Sahm, heating) → RED state
	// but RED-2 target. Simulate an already-pending RED so it confirms this close.
	ctx := ctxMap(false, "DEATH", -3.0, "WIDE", "NORMAL", "NORMAL", "CONTANGO", "NORMAL", true, 45, "HEATING")
	// One short of the persistence requirement, so this close confirms RED.
	prior := evaluator.State{Name: evaluator.StateAmber, PendingName: evaluator.StateRed, PendingCloses: p.Evaluation.PersistenceCloses - 1}
	dec, _ := evaluator.Evaluate(ctx, p, prior)
	if dec.State != evaluator.StateRed {
		t.Fatalf("state: got %s, want RED (%v)", dec.State, dec.Reasons)
	}
	if dec.AllocationName != "red_2" {
		t.Errorf("escalated allocation: got %s, want red_2 (>=2 Tier-3)", dec.AllocationName)
	}
}

func TestEvaluate_ReEntry_TrendRepairsToGreen(t *testing.T) {
	p := loadPolicy(t)
	// Coming from RED with the min-dwell already satisfied: trend back above the
	// 200-day and credit normal → GREEN.
	ctx := ctxMap(true, "GOLDEN", 5.0, "NORMAL", "NORMAL", "NORMAL", "CONTANGO", "NORMAL", false, 65, "COOLING")
	prior := evaluator.State{Name: evaluator.StateRed, WeeksInState: 6}
	dec, _ := evaluator.Evaluate(ctx, p, prior)
	if dec.State != evaluator.StateGreen {
		t.Errorf("state: got %s, want GREEN on re-entry (%v)", dec.State, dec.Reasons)
	}
	if !dec.Changed {
		t.Error("expected Changed=true on RED->GREEN")
	}
}

func TestEvaluate_MinDwell_HoldsDefensiveThroughWhipsaw(t *testing.T) {
	p := loadPolicy(t)
	// Trend has repaired (would be GREEN) but we're only 1 week into RED — the
	// min-dwell must hold RED rather than whipsaw straight back out.
	ctx := ctxMap(true, "GOLDEN", 5.0, "NORMAL", "NORMAL", "NORMAL", "CONTANGO", "NORMAL", false, 65, "COOLING")
	prior := evaluator.State{Name: evaluator.StateRed, WeeksInState: 1}
	dec, next := evaluator.Evaluate(ctx, p, prior)
	if dec.State != evaluator.StateRed {
		t.Errorf("should hold RED under min-dwell, got %s (%v)", dec.State, dec.Reasons)
	}
	if next.WeeksInState != 2 {
		t.Errorf("WeeksInState should increment to 2, got %d", next.WeeksInState)
	}
}

func TestEvaluate_MissingMacro_IsPermissive(t *testing.T) {
	p := loadPolicy(t)
	// No macro_signals block at all (context-service macro unavailable). Trend is
	// fine, so no credit signals firing → GREEN, no panic.
	ctx := map[string]any{
		"sp500_trend": map[string]any{"above_200": true, "cross_state": "GOLDEN", "vs_sma_200": 6.0},
		"breadth":     map[string]any{"pct_above_200": 60.0},
	}
	dec, _ := evaluator.Evaluate(ctx, p, evaluator.State{Name: evaluator.StateGreen})
	if dec.State != evaluator.StateGreen {
		t.Errorf("state: got %s, want GREEN with macro absent (%v)", dec.State, dec.Reasons)
	}
}

// ---- EvaluateCrisis (B6 intra-week check) ---------------------------------

func TestEvaluateCrisis_EscalatesToBlack(t *testing.T) {
	p := loadPolicy(t)
	// Broken trend + HY CRISIS mid-week -> BLACK immediately.
	ctx := ctxMap(false, "DEATH", -4.0, "CRISIS", "NORMAL", "NORMAL", "CONTANGO", "NORMAL", false, 40, "STABLE")
	dec, next, fired := evaluator.EvaluateCrisis(ctx, p, evaluator.State{Name: evaluator.StateRed})
	if !fired {
		t.Fatal("expected the crisis check to fire")
	}
	if dec.State != evaluator.StateBlack || next.Name != evaluator.StateBlack {
		t.Errorf("expected BLACK, got dec=%s next=%s", dec.State, next.Name)
	}
	if dec.AllocationName != "red_2" {
		t.Errorf("BLACK allocation: got %s, want red_2", dec.AllocationName)
	}
}

func TestEvaluateCrisis_NoCrisis_LeavesStateAndCountersUntouched(t *testing.T) {
	p := loadPolicy(t)
	// Trend broken, credit stressed, but no CRISIS: the daily check must NOT
	// advance the weekly RED clock or change state.
	ctx := ctxMap(false, "DEATH", -3.0, "WIDE", "WIDE", "NORMAL", "CONTANGO", "NORMAL", false, 45, "STABLE")
	prior := evaluator.State{Name: evaluator.StateAmber, PendingName: evaluator.StateRed, PendingCloses: 1}
	dec, next, fired := evaluator.EvaluateCrisis(ctx, p, prior)
	if fired {
		t.Error("no crisis -> should not fire")
	}
	if next != prior {
		t.Errorf("state/counters must be untouched: got %+v, want %+v", next, prior)
	}
	if dec.State != evaluator.StateAmber {
		t.Errorf("state: got %s, want unchanged AMBER", dec.State)
	}
}

func TestEvaluateCrisis_AlreadyBlack_DoesNotRefire(t *testing.T) {
	p := loadPolicy(t)
	ctx := ctxMap(false, "DEATH", -5.0, "CRISIS", "CRISIS", "CRISIS", "BACKWARDATION", "NORMAL", true, 15, "HEATING")
	if _, _, fired := evaluator.EvaluateCrisis(ctx, p, evaluator.State{Name: evaluator.StateBlack}); fired {
		t.Error("already BLACK -> crisis check should not re-fire")
	}
}
