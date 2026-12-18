package cel

import (
	"reflect"
	"strings"
	"testing"
)

func TestClauses(t *testing.T) {
	env := newTestEnv(t)
	tests := []struct {
		src  string
		want []Clause
	}{
		{"", []Clause{{}}},
		{"run.spec == 'plan-epic' && run.outcome == 'single'", []Clause{{
			{Path: "run.spec", Op: OpEq, Values: []any{"plan-epic"}},
			{Path: "run.outcome", Op: OpEq, Values: []any{"single"}},
		}}},
		{"'merge' == run.spec", []Clause{{{Path: "run.spec", Op: OpEq, Values: []any{"merge"}}}}},
		{"run.outcome in ['needs-human', 'blocked'] || (run.spec in ['a', 'b'] && item.count('a') + item.count('b') >= 3)", []Clause{
			{{Path: "run.outcome", Op: OpIn, Values: []any{"needs-human", "blocked"}}},
			{{Path: "run.spec", Op: OpIn, Values: []any{"a", "b"}}},
		}},
		{"(run.spec == 'x' || run.spec == 'y') && item.count('docs-review') < 3", []Clause{
			{{Path: "run.spec", Op: OpEq, Values: []any{"x"}}, {Path: CountPath, Arg: "docs-review", Op: OpLt, Values: []any{int64(3)}}},
			{{Path: "run.spec", Op: OpEq, Values: []any{"y"}}, {Path: CountPath, Arg: "docs-review", Op: OpLt, Values: []any{int64(3)}}},
		}},
		{"3 > item.count('implement')", []Clause{{{Path: CountPath, Arg: "implement", Op: OpLt, Values: []any{int64(3)}}}}},
		{"has(item.state.plan) && !has(item.state.announced) && item.state['review'] != 'approved'", []Clause{{
			{Path: "item.state.plan", Op: OpHas},
			{Path: "item.state.announced", Op: OpNotHas},
			{Path: "item.state.review", Op: OpNe, Values: []any{"approved"}},
		}}},
		// Unread tests constrain nothing: a comprehension, a negated group, a comparison of two fields.
		{"item.links.exists(l, l.primary == true) && !(run.spec == 'x') && item.state.manifest == params.trainManifest", []Clause{{}}},
		{"'train:done' in event.issue.labels && event.train.dryRun == false", []Clause{{{Path: "event.train.dryRun", Op: OpEq, Values: []any{false}}}}},
		// A ternary on one equality: each branch under its condition, the else under its opposite.
		{"event.type == 'factory.run.failed' ? run.status != 'cancelled' : (run.outcome == 'x' || run.spec == 'y')", []Clause{
			{{Path: "event.type", Op: OpEq, Values: []any{"factory.run.failed"}}, {Path: "run.status", Op: OpNe, Values: []any{"cancelled"}}},
			{{Path: "event.type", Op: OpNe, Values: []any{"factory.run.failed"}}, {Path: "run.outcome", Op: OpEq, Values: []any{"x"}}},
			{{Path: "event.type", Op: OpNe, Values: []any{"factory.run.failed"}}, {Path: "run.spec", Op: OpEq, Values: []any{"y"}}},
		}},
		// Any other condition leaves the ternary unread.
		{"run.outcome in ['a', 'b'] ? run.spec == 'x' : run.spec == 'y'", []Clause{{}}},
		// A condition only partly read (the exists) must not narrow the else branch.
		{"event.type == 'factory.run.failed' && item.links.exists(l, l.kind == 'pr') ? run.spec == 'x' : run.spec == 'y'", []Clause{{}}},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			p, err := env.Compile(tt.src, Where)
			if err != nil {
				t.Fatal(err)
			}
			if got := p.Clauses(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Clauses() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestClausesBound(t *testing.T) {
	env := newTestEnv(t)
	// 2^7 = 128 clauses once expanded: over the bound, so nothing is read.
	src := strings.Repeat("(run.spec == 'a' || run.spec == 'b') && ", 6) + "(run.spec == 'a' || run.spec == 'b')"
	p, err := env.Compile(src, Where)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Clauses(); !reflect.DeepEqual(got, []Clause{{}}) {
		t.Errorf("Clauses() = %d clauses, want one empty clause", len(got))
	}
}
