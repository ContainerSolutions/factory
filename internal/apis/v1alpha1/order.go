package v1alpha1

import (
	"errors"
	"fmt"
	"math"
	"regexp"
)

// Phase is a rule's place in the evaluation order. Rules run gate first, then record, act
// and notify; each phase is a band of priorities.
type Phase string

// Phases, in evaluation order.
const (
	// PhaseGate rules stop or allow the rest (closed-gate).
	PhaseGate Phase = "gate"
	// PhaseRecord rules write state the rules after them read (record-*-outcome).
	PhaseRecord Phase = "record"
	// PhaseAct rules dispatch tasks and run effects. A rule without phase or priority is
	// here.
	PhaseAct Phase = "act"
	// PhaseNotify rules announce what the rules before them did.
	PhaseNotify Phase = "notify"
)

// Phases lists the phases in evaluation order.
func Phases() []Phase { return []Phase{PhaseGate, PhaseRecord, PhaseAct, PhaseNotify} }

// Band is a phase's priorities: from Min to Max, both included, and Default for a rule of the
// phase without a priority. The bands cover every priority, without gaps.
type Band struct{ Min, Max, Default int }

var bands = map[Phase]Band{
	PhaseGate:   {Min: 1000, Max: math.MaxInt, Default: 1000},
	PhaseRecord: {Min: 100, Max: 999, Default: 100},
	PhaseAct:    {Min: -99, Max: 99, Default: 0},
	PhaseNotify: {Min: math.MinInt, Max: -100, Default: -100},
}

// PhaseBand returns the phase's band; ok is false for an unknown phase.
func PhaseBand(p Phase) (b Band, ok bool) {
	b, ok = bands[p]
	return b, ok
}

// Contains reports whether priority is in the band.
func (b Band) Contains(priority int) bool { return priority >= b.Min && priority <= b.Max }

// String is the band as a range, e.g. "100 to 999" or "1000 and above".
func (b Band) String() string {
	switch {
	case b.Max == math.MaxInt:
		return fmt.Sprintf("%d and above", b.Min)
	case b.Min == math.MinInt:
		return fmt.Sprintf("%d and below", b.Max)
	default:
		return fmt.Sprintf("%d to %d", b.Min, b.Max)
	}
}

// PhaseOf is the phase whose band holds priority.
func PhaseOf(priority int) Phase {
	for _, p := range Phases() {
		if bands[p].Contains(priority) {
			return p
		}
	}
	return PhaseAct // unreachable: the bands cover every int
}

// EffectivePriority is the priority the engine orders the rule by: its priority, or with a
// phase and no priority (0), the phase's default.
func (s *RuleSpec) EffectivePriority() int {
	if b, ok := bands[s.Phase]; ok && s.Priority == 0 {
		return b.Default
	}
	return s.Priority
}

// EffectivePhase is the rule's phase, or the phase whose band holds its priority.
func (s *RuleSpec) EffectivePhase() Phase {
	if s.Phase != "" {
		return s.Phase
	}
	return PhaseOf(s.Priority)
}

// ErrPriorityOutsidePhase is a rule priority outside its phase's band.
var ErrPriorityOutsidePhase = errors.New("priority outside the phase's band")

var varNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// validateOrder checks that a rule with a phase and a priority has the priority in the
// phase's band.
func (s *RuleSpec) validateOrder() error {
	b, ok := bands[s.Phase]
	if !ok || s.Priority == 0 || b.Contains(s.Priority) {
		return nil
	}
	return &ValidationError{
		Field:   "priority",
		Message: fmt.Sprintf("%d is outside phase %s's band (%s)", s.Priority, s.Phase, b),
		Err:     ErrPriorityOutsidePhase,
	}
}
