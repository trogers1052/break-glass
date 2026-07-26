// Package evaluator interprets the break-glass policy against a market:context
// snapshot and produces a state decision (GREEN/AMBER/RED/BLACK + target
// allocation).
//
// It is pure: given the same market:context, policy, and prior state it returns
// the same decision. That keeps the state machine table-testable and lets the
// B7 backtest reuse the exact same logic the live service runs.
package evaluator

import (
	"fmt"
	"math"
	"strings"

	"github.com/trogers1052/break-glass/internal/policy"
)

// State names.
const (
	StateGreen = "GREEN"
	StateAmber = "AMBER"
	StateRed   = "RED"
	StateBlack = "BLACK"
)

// State is the carry-over between evaluations, tracking the persistence a RED
// escalation requires. B4 persists it across restarts; B3 keeps it in memory.
type State struct {
	Name          string `json:"name"`                     // last confirmed state
	PendingName   string `json:"pending_name,omitempty"`   // candidate awaiting persistence confirmation
	PendingCloses int    `json:"pending_closes,omitempty"` // consecutive evaluations the candidate has held
	WeeksInState  int    `json:"weeks_in_state,omitempty"` // evaluations spent in the current confirmed state
}

// Decision is the output of one evaluation.
type Decision struct {
	State          string
	Allocation     policy.Allocation
	AllocationName string
	Alert          string              // none | info | loud
	Firing         map[string][]string // tier -> firing signal ids
	Crisis         []string
	WithinBuffer   bool
	Changed        bool // state changed vs prior
	Reasons        []string
}

// Evaluate interprets ctx (a parsed market:context) against pol given the prior
// state, and returns the decision plus the next carry-over state.
func Evaluate(ctx map[string]any, pol *policy.Policy, prior State) (Decision, State) {
	sg := evalAllSignals(ctx, pol)
	tier1, tier2, tier3 := sg.tier1, sg.tier2, sg.tier3
	inCrisis := sg.inCrisis
	withinBuffer := sg.withinBuffer
	firing := sg.firing
	crisis := sg.crisis

	// Candidate state from the signals (before persistence).
	candidate := StateGreen
	switch {
	case tier1 >= 1 && tier2 >= 1 && inCrisis:
		candidate = StateBlack // crisis on a broken trend — the "this is 2008" switch
	case tier1 >= 1 && tier2 >= 1:
		candidate = StateRed
	case tier1 >= 1 || tier2 >= 1 || withinBuffer:
		candidate = StateAmber
	}

	// Persistence: RED requires the candidate to hold persist_closes consecutive
	// evaluations. BLACK (crisis) may fire intra-week, so it skips persistence.
	// GREEN/AMBER are cheap and reversible, so they apply immediately.
	persist := pol.Evaluation.PersistenceCloses
	if persist < 1 {
		persist = 1
	}
	next := prior
	confirmed := candidate

	if candidate == StateRed {
		if prior.PendingName == StateRed {
			next.PendingCloses = prior.PendingCloses + 1
		} else {
			next.PendingName = StateRed
			next.PendingCloses = 1
		}
		if next.PendingCloses < persist {
			confirmed = holdDuringPending(prior.Name) // not yet confirmed
		}
	} else {
		next.PendingName = ""
		next.PendingCloses = 0
	}

	// Min-dwell hysteresis: once defensive (RED/BLACK), don't de-escalate until
	// the minimum dwell has elapsed. This merges 200-day whipsaw into a single
	// episode and enforces the spec's minimum gap between reallocations.
	// Escalation (getting more defensive) is always allowed immediately.
	if isDefensive(prior.Name) && severity(confirmed) < severity(prior.Name) &&
		prior.WeeksInState < pol.Evaluation.MinDwellWeeks {
		confirmed = prior.Name
	}

	if confirmed == prior.Name {
		next.WeeksInState = prior.WeeksInState + 1
	} else {
		next.WeeksInState = 1
	}
	next.Name = confirmed

	// Escalation: a confirmed RED with deep macro agreement (>=2 Tier-3) takes the
	// RED-2 target while staying in the RED state.
	allocName := allocationFor(pol, confirmed)
	if confirmed == StateRed && tier3 >= 2 {
		if _, ok := pol.Allocations["red_2"]; ok {
			allocName = "red_2"
		}
	}

	dec := Decision{
		State:          confirmed,
		Allocation:     pol.Allocations[allocName],
		AllocationName: allocName,
		Alert:          alertFor(pol, confirmed),
		Firing:         firing,
		Crisis:         crisis,
		WithinBuffer:   withinBuffer,
		Changed:        confirmed != prior.Name,
	}
	dec.Reasons = buildReasons(tier1, tier2, tier3, inCrisis, withinBuffer, candidate, confirmed, next.PendingCloses, persist)
	return dec, next
}

// EvaluateCrisis runs the intra-week daily crisis check. It escalates to BLACK
// when a broken trend (Tier-1) coincides with a crisis signal, but never
// advances the weekly RED persistence clock nor changes GREEN/AMBER/RED — those
// are decided only on the weekly close. The bool reports whether state changed.
func EvaluateCrisis(ctx map[string]any, pol *policy.Policy, prior State) (Decision, State, bool) {
	sg := evalAllSignals(ctx, pol)

	if sg.tier1 >= 1 && sg.inCrisis && prior.Name != StateBlack {
		next := prior
		next.Name = StateBlack
		next.WeeksInState = 1 // entering BLACK fresh
		allocName := allocationFor(pol, StateBlack)
		dec := Decision{
			State:          StateBlack,
			Allocation:     pol.Allocations[allocName],
			AllocationName: allocName,
			Alert:          alertFor(pol, StateBlack),
			Firing:         sg.firing,
			Crisis:         sg.crisis,
			WithinBuffer:   sg.withinBuffer,
			Changed:        true,
			Reasons:        []string{fmt.Sprintf("intra-week crisis: tier1=%d crisis=%d -> BLACK", sg.tier1, len(sg.crisis))},
		}
		return dec, next, true
	}

	// No intra-week escalation — leave the weekly state and counters untouched.
	return Decision{
		State:          prior.Name,
		AllocationName: allocationFor(pol, prior.Name),
		Firing:         sg.firing,
		Crisis:         sg.crisis,
		WithinBuffer:   sg.withinBuffer,
	}, prior, false
}

// signals holds one evaluation of the policy's signal tiers against a context.
type signals struct {
	firing              map[string][]string
	crisis              []string
	tier1, tier2, tier3 int
	inCrisis            bool
	withinBuffer        bool
}

// evalAllSignals fires every policy signal against ctx and tallies the tiers.
func evalAllSignals(ctx map[string]any, pol *policy.Policy) signals {
	firing := map[string][]string{}
	for tier, sigs := range pol.Signals {
		for _, s := range sigs {
			if evalSignal(ctx, s) {
				firing[tier] = append(firing[tier], s.ID)
			}
		}
	}
	var crisis []string
	for _, s := range pol.Crisis {
		if evalSignal(ctx, s) {
			crisis = append(crisis, s.ID)
		}
	}
	return signals{
		firing:       firing,
		crisis:       crisis,
		tier1:        len(firing["tier1_primary"]),
		tier2:        len(firing["tier2_confirmation"]),
		tier3:        len(firing["tier3_corroboration"]),
		inCrisis:     len(crisis) > 0,
		withinBuffer: priceWithinBuffer(ctx, pol.Evaluation.BufferPct),
	}
}

// holdDuringPending decides what to report while a RED candidate awaits its
// persistence confirmation: a standing RED/BLACK stays put; anything else is
// elevated to AMBER (watch).
func holdDuringPending(prior string) string {
	switch prior {
	case StateRed, StateBlack:
		return prior
	default:
		return StateAmber
	}
}

// severity orders the states so hysteresis can tell escalation from de-escalation.
func severity(name string) int {
	switch name {
	case StateBlack:
		return 3
	case StateRed:
		return 2
	case StateAmber:
		return 1
	default:
		return 0
	}
}

func isDefensive(name string) bool {
	return name == StateRed || name == StateBlack
}

func allocationFor(pol *policy.Policy, state string) string {
	if st, ok := pol.States[state]; ok {
		return st.Allocation
	}
	return ""
}

func alertFor(pol *policy.Policy, state string) string {
	if st, ok := pol.States[state]; ok && st.Alert != "" {
		return st.Alert
	}
	return "none"
}

// priceWithinBuffer reports whether the S&P is within ±bufferPct of its 200-day.
func priceWithinBuffer(ctx map[string]any, bufferPct float64) bool {
	v, ok := resolve(ctx, "sp500_trend.vs_sma_200")
	if !ok {
		return false
	}
	f, ok := toFloat(v)
	return ok && math.Abs(f) <= bufferPct
}

// --- signal resolution ------------------------------------------------------

// evalSignal resolves a signal's source path in ctx and applies its condition.
// A missing path (e.g. macro unavailable) means the signal does not fire.
func evalSignal(ctx map[string]any, s policy.Signal) bool {
	v, ok := resolve(ctx, s.Source)
	if !ok {
		return false
	}
	switch s.Condition {
	case "is_true":
		b, _ := v.(bool)
		return b
	case "is_false":
		b, ok := v.(bool)
		return ok && !b
	case "equals":
		return fmt.Sprint(v) == fmt.Sprint(s.Value)
	case "in":
		return inList(v, s.Value)
	case "not_in":
		return !inList(v, s.Value)
	case "less_than":
		f, ok1 := toFloat(v)
		t, ok2 := toFloat(s.Value)
		return ok1 && ok2 && f < t
	case "greater_than":
		f, ok1 := toFloat(v)
		t, ok2 := toFloat(s.Value)
		return ok1 && ok2 && f > t
	default:
		return false
	}
}

// resolve walks a dotted path (e.g. "macro_signals.hy_level") through a parsed
// JSON object. Returns (value, true) or (nil, false) if any segment is missing.
func resolve(ctx map[string]any, path string) (any, bool) {
	var cur any = ctx
	for _, p := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[p]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

// inList reports whether v equals (by string form) any element of list, where
// list is a YAML sequence ([]any).
func inList(v, list any) bool {
	items, ok := list.([]any)
	if !ok {
		return false
	}
	vs := fmt.Sprint(v)
	for _, it := range items {
		if fmt.Sprint(it) == vs {
			return true
		}
	}
	return false
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func buildReasons(tier1, tier2, tier3 int, inCrisis, withinBuffer bool, candidate, confirmed string, pending, persist int) []string {
	var r []string
	r = append(r, fmt.Sprintf("tier1=%d tier2=%d tier3=%d crisis=%t buffer=%t", tier1, tier2, tier3, inCrisis, withinBuffer))
	if candidate != confirmed {
		r = append(r, fmt.Sprintf("candidate %s awaiting persistence (%d/%d closes) — holding %s", candidate, pending, persist, confirmed))
	}
	return r
}
