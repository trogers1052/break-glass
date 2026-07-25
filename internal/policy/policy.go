// Package policy loads and validates the declarative break-glass policy
// (config/policy.yaml): the GREEN/AMBER/RED/BLACK state machine, its signal
// tiers, and the fund ladder. It is the single source of truth the B3 evaluator
// and the B7 backtest both consume, so live and backtest can never drift.
package policy

import (
	"fmt"
	"math"
	"os"

	"gopkg.in/yaml.v3"
)

const allocationTolerance = 0.5 // percentage points a ladder may deviate from 100

var requiredStates = []string{"GREEN", "AMBER", "RED", "BLACK"}

// Policy is the full parsed policy document.
type Policy struct {
	Version     int                   `yaml:"version"`
	Evaluation  Evaluation            `yaml:"evaluation"`
	Signals     map[string][]Signal   `yaml:"signals"`
	Crisis      []Signal              `yaml:"crisis"`
	States      map[string]State      `yaml:"states"`
	Reentry     Reentry               `yaml:"reentry"`
	Allocations map[string]Allocation `yaml:"allocations"`
}

// Evaluation holds the cadence and whipsaw-discipline parameters.
type Evaluation struct {
	Basis                        string  `yaml:"basis"`
	CrisisCheck                  string  `yaml:"crisis_check"`
	PersistenceCloses            int     `yaml:"persistence_closes"`
	MinDwellWeeks                int     `yaml:"min_dwell_weeks"`
	BufferPct                    float64 `yaml:"buffer_pct"`
	FalsePositiveBudgetPerDecade []int   `yaml:"false_positive_budget_per_decade"`
}

// Signal is one condition over a market:context field.
type Signal struct {
	ID          string `yaml:"id"`
	Source      string `yaml:"source"`
	Condition   string `yaml:"condition"`
	Value       any    `yaml:"value,omitempty"`
	Description string `yaml:"description,omitempty"`
}

// State is one node of the state machine. The enter/escalate conditions are kept
// as loosely-typed trees here; the B3 evaluator gives them meaning.
type State struct {
	Description        string `yaml:"description"`
	Allocation         string `yaml:"allocation"`
	Alert              string `yaml:"alert,omitempty"`
	EnterWhen          any    `yaml:"enter_when,omitempty"`
	EscalateToRed2When any    `yaml:"escalate_to_red_2_when,omitempty"`
}

// Reentry holds the rules for climbing back toward GREEN.
type Reentry struct {
	Trigger        any    `yaml:"trigger"`
	Accelerator    Signal `yaml:"accelerator"`
	Tranches       int    `yaml:"tranches"`
	FailsafeMonths int    `yaml:"failsafe_months"`
}

// Allocation maps a fund label to its target weight (percent).
type Allocation map[string]float64

// Load reads, parses, and validates the policy at path.
func Load(path string) (*Policy, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read policy: %w", err)
	}
	var p Policy
	if err := yaml.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("parse policy: %w", err)
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("invalid policy: %w", err)
	}
	return &p, nil
}

// Validate checks the structural invariants that make the policy safe to act on:
// every ladder sums to 100%, all ladders reference the same fund set, and every
// required state maps to a defined allocation.
func (p *Policy) Validate() error {
	if len(p.Allocations) == 0 {
		return fmt.Errorf("no allocations defined")
	}

	for name, alloc := range p.Allocations {
		sum := 0.0
		for _, w := range alloc {
			sum += w
		}
		if math.Abs(sum-100.0) > allocationTolerance {
			return fmt.Errorf("allocation %q sums to %.1f%%, want 100%%", name, sum)
		}
	}

	if err := p.validateConsistentFunds(); err != nil {
		return err
	}

	for _, s := range requiredStates {
		st, ok := p.States[s]
		if !ok {
			return fmt.Errorf("missing required state %q", s)
		}
		if st.Allocation == "" {
			return fmt.Errorf("state %q has no allocation", s)
		}
		if _, ok := p.Allocations[st.Allocation]; !ok {
			return fmt.Errorf("state %q references unknown allocation %q", s, st.Allocation)
		}
	}
	return nil
}

// validateConsistentFunds ensures every ladder lists the same funds — a fund
// missing from one ladder would silently zero-weight it on a transition.
func (p *Policy) validateConsistentFunds() error {
	var refName string
	var refFunds map[string]bool
	for name, alloc := range p.Allocations {
		funds := make(map[string]bool, len(alloc))
		for f := range alloc {
			funds[f] = true
		}
		if refFunds == nil {
			refName, refFunds = name, funds
			continue
		}
		if len(funds) != len(refFunds) {
			return fmt.Errorf("allocation %q has %d funds but %q has %d — ladders must match",
				name, len(funds), refName, len(refFunds))
		}
		for f := range refFunds {
			if !funds[f] {
				return fmt.Errorf("allocation %q is missing fund %q present in %q", name, f, refName)
			}
		}
	}
	return nil
}
