package cel

import (
	"context"
	"errors"
	"testing"
)

func TestExpandVars(t *testing.T) {
	vars := map[string]string{"v": "event.train.repos", "ok": " run.outcome == 'done' \n"}
	tests := []struct {
		name, src, want string
		err             error
	}{
		{"none", "run.spec == 'x'", "run.spec == 'x'", nil},
		{"one", "size(vars.v) > 0", "size((event.train.repos)) > 0", nil},
		{"twice, trimmed", "vars.ok || !vars.ok", "(run.outcome == 'done') || !(run.outcome == 'done')", nil},
		{"at the start and the end", "vars.v", "(event.train.repos)", nil},
		{"in a string", `"vars.v" == 'vars.ok' && '''vars.v''' != r"vars.\v"`, `"vars.v" == 'vars.ok' && '''vars.v''' != r"vars.\v"`, nil},
		{"escaped quote in a string", `'it\'s vars.v' == vars.v`, `'it\'s vars.v' == (event.train.repos)`, nil},
		{"a field named vars", "event.vars.v == myvars.v", "event.vars.v == myvars.v", nil},
		{"unknown", "vars.nope", "", ErrUnknownVar},
		{"index", "vars['v']", "", ErrVarsUse},
		{"bare", "size(vars) > 0", "", ErrVarsUse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ExpandVars(tt.src, vars)
			if !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
			if got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// TestExpandVarsIsLazy: a var is evaluated only where the where reaches it, so a var that
// would fail on this event doesn't make the where fail when a guard short-circuits.
func TestExpandVarsIsLazy(t *testing.T) {
	env, err := NewEnv()
	if err != nil {
		t.Fatal(err)
	}
	src, err := ExpandVars("has(event.train) && size(vars.repos) > 0", map[string]string{"repos": "event.train.repos"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := env.Compile(src, Where)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := p.EvalBool(context.Background(), Activation{Event: map[string]any{"type": "issue.closed"}})
	if err != nil || ok {
		t.Fatalf("EvalBool = %v, %v; want false, nil", ok, err)
	}
}
