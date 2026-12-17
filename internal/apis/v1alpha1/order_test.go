package v1alpha1

import (
	"errors"
	"testing"
)

func TestRuleSpecOrder(t *testing.T) {
	tests := []struct {
		name     string
		spec     RuleSpec
		priority int
		phase    Phase
		err      bool
	}{
		{"neither", RuleSpec{}, 0, PhaseAct, false},
		{"priority only", RuleSpec{Priority: 1000}, 1000, PhaseGate, false},
		{"priority only, outside every phase's default", RuleSpec{Priority: 5}, 5, PhaseAct, false},
		{"priority only, negative", RuleSpec{Priority: -500}, -500, PhaseNotify, false},
		{"gate", RuleSpec{Phase: PhaseGate}, 1000, PhaseGate, false},
		{"record", RuleSpec{Phase: PhaseRecord}, 100, PhaseRecord, false},
		{"act", RuleSpec{Phase: PhaseAct}, 0, PhaseAct, false},
		{"notify", RuleSpec{Phase: PhaseNotify}, -100, PhaseNotify, false},
		{"act with a tiebreak", RuleSpec{Phase: PhaseAct, Priority: 50}, 50, PhaseAct, false},
		{"record at the top of its band", RuleSpec{Phase: PhaseRecord, Priority: 999}, 999, PhaseRecord, false},
		{"gate below its band", RuleSpec{Phase: PhaseGate, Priority: 50}, 50, PhaseGate, true},
		{"act above its band", RuleSpec{Phase: PhaseAct, Priority: 100}, 100, PhaseAct, true},
		{"notify above its band", RuleSpec{Phase: PhaseNotify, Priority: -99}, -99, PhaseNotify, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.spec.EffectivePriority(); got != tt.priority {
				t.Errorf("EffectivePriority = %d, want %d", got, tt.priority)
			}
			if got := tt.spec.EffectivePhase(); got != tt.phase {
				t.Errorf("EffectivePhase = %s, want %s", got, tt.phase)
			}
			err := tt.spec.validate("spec")
			if (err != nil) != tt.err {
				t.Fatalf("validate = %v, want error %v", err, tt.err)
			}
			if err != nil && !errors.Is(err, ErrPriorityOutsidePhase) {
				t.Errorf("validate = %v, want ErrPriorityOutsidePhase", err)
			}
		})
	}
}

func TestPhaseBands(t *testing.T) {
	// The bands follow the phases' order without gaps or overlaps.
	prev := Band{}
	for i, p := range Phases() {
		b, ok := PhaseBand(p)
		if !ok {
			t.Fatalf("%s has no band", p)
		}
		if !b.Contains(b.Default) {
			t.Errorf("%s: default %d is outside %s", p, b.Default, b)
		}
		if i > 0 && b.Max != prev.Min-1 {
			t.Errorf("%s ends at %d, want %d (just below the band before it)", p, b.Max, prev.Min-1)
		}
		prev = b
	}
	if _, ok := PhaseBand("later"); ok {
		t.Error("unknown phase has a band")
	}
}

func TestRuleSpecVarNames(t *testing.T) {
	for name, ok := range map[string]bool{"versions": true, "_x1": true, "1x": false, "a-b": false, "": false} {
		err := (&RuleSpec{Vars: map[string]string{name: "true"}}).validate("spec")
		if (err == nil) != ok {
			t.Errorf("var %q: validate = %v, want ok %v", name, err, ok)
		}
	}
}

func TestWorkspaceEnvironmentRefExcludesEnvironment(t *testing.T) {
	w := Workspace{EnvironmentRef: "local-dev", Environment: &EnvironmentSpec{Up: "true"}}
	if err := w.Validate(); !errors.Is(err, ErrEnvRefAndInline) {
		t.Fatalf("Validate = %v, want ErrEnvRefAndInline", err)
	}
	if err := (&Workspace{EnvironmentRef: "local-dev"}).Validate(); err != nil {
		t.Fatalf("ref alone: %v", err)
	}
}
