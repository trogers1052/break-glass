package policy_test

import (
	"math"
	"testing"

	"github.com/trogers1052/break-glass/internal/policy"
)

const policyPath = "../../config/policy.yaml"

func TestLoad_RealPolicyValidates(t *testing.T) {
	p, err := policy.Load(policyPath)
	if err != nil {
		t.Fatalf("config/policy.yaml should load and validate: %v", err)
	}
	if p.Version != 1 {
		t.Errorf("version: got %d, want 1", p.Version)
	}
}

func TestLoad_AllStatesPresentAndMapped(t *testing.T) {
	p, err := policy.Load(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"GREEN": "green", "AMBER": "green", "RED": "red_1", "BLACK": "red_2"}
	for state, alloc := range want {
		st, ok := p.States[state]
		if !ok {
			t.Errorf("missing state %s", state)
			continue
		}
		if st.Allocation != alloc {
			t.Errorf("state %s allocation: got %s, want %s", state, st.Allocation, alloc)
		}
	}
}

func TestLoad_AllocationsSumTo100AndMatchFunds(t *testing.T) {
	p, err := policy.Load(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	for name, alloc := range p.Allocations {
		sum := 0.0
		for _, w := range alloc {
			sum += w
		}
		if math.Abs(sum-100.0) > 0.5 {
			t.Errorf("allocation %s sums to %.1f, want 100", name, sum)
		}
	}
	if n := len(p.Allocations["green"]); n != 10 {
		t.Errorf("green ladder funds: got %d, want 10", n)
	}
}

func TestLoad_DefenseSleeveGrowsAsWeDeRisk(t *testing.T) {
	// The pure-defense sleeve (PIMCO Income + MyCompass Conservative) must grow
	// monotonically GREEN -> RED-1 -> RED-2.
	p, err := policy.Load(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	defense := func(a policy.Allocation) float64 {
		return a["PIMCO Income Fund (3524)"] + a["MyCompass Conservative Ret (D375)"]
	}
	g := defense(p.Allocations["green"])
	r1 := defense(p.Allocations["red_1"])
	r2 := defense(p.Allocations["red_2"])
	if !(g < r1 && r1 < r2) {
		t.Errorf("defense sleeve must grow: green(%.0f) < red_1(%.0f) < red_2(%.0f)", g, r1, r2)
	}
}

func TestValidate_RejectsBadAllocationSum(t *testing.T) {
	p := &policy.Policy{
		States: map[string]policy.State{
			"GREEN": {Allocation: "green"}, "AMBER": {Allocation: "green"},
			"RED": {Allocation: "green"}, "BLACK": {Allocation: "green"},
		},
		Allocations: map[string]policy.Allocation{
			"green": {"A": 50, "B": 40}, // sums to 90
		},
	}
	if err := p.Validate(); err == nil {
		t.Error("Validate should reject an allocation that does not sum to 100")
	}
}

func TestValidate_RejectsMismatchedFundSets(t *testing.T) {
	p := &policy.Policy{
		States: map[string]policy.State{
			"GREEN": {Allocation: "green"}, "AMBER": {Allocation: "green"},
			"RED": {Allocation: "red_1"}, "BLACK": {Allocation: "red_1"},
		},
		Allocations: map[string]policy.Allocation{
			"green": {"A": 60, "B": 40},
			"red_1": {"A": 100}, // missing fund B
		},
	}
	if err := p.Validate(); err == nil {
		t.Error("Validate should reject ladders with mismatched fund sets")
	}
}
