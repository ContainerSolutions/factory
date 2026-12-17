package cel

import (
	"slices"
	"strings"
	"testing"
)

// TestReferenceComplete fails when a variable, function or macro of the environment has no
// description or a macro no signature, and when a description names nothing the environment
// declares (a stale entry).
func TestReferenceComplete(t *testing.T) {
	env, err := NewEnv()
	if err != nil {
		t.Fatal(err)
	}
	ref := env.Reference()
	described := map[string]bool{}
	for _, v := range ref.Variables {
		if v.Description == "" {
			t.Errorf("variable %s has no description (variableDocs)", v.Name)
		}
	}
	for _, f := range ref.Functions {
		described[f.Name] = true
		if f.Description == "" {
			t.Errorf("function %s has no description (functionDocs)", f.Name)
		}
		if len(f.Signatures) == 0 || slices.ContainsFunc(f.Signatures, func(s string) bool { return strings.Contains(s, "(…)") }) {
			t.Errorf("function %s: signatures %v (a macro needs macroSignatures)", f.Name, f.Signatures)
		}
	}
	for name := range functionDocs {
		if !described[name] {
			t.Errorf("functionDocs[%q] describes nothing the environment declares", name)
		}
	}
	if len(ref.Variables) != len(variableDocs) {
		t.Errorf("%d variables, %d variableDocs", len(ref.Variables), len(variableDocs))
	}
}

// TestReferenceShape checks a few entries as the reference shows them.
func TestReferenceShape(t *testing.T) {
	env, err := NewEnv()
	if err != nil {
		t.Fatal(err)
	}
	ref := env.Reference()
	find := func(name string) FunctionDoc {
		i := slices.IndexFunc(ref.Functions, func(f FunctionDoc) bool { return f.Name == name })
		if i < 0 {
			t.Fatalf("no function %s", name)
		}
		return ref.Functions[i]
	}
	if got := find("glob").Signatures; !slices.Equal(got, []string{"glob(string, string) -> bool"}) {
		t.Errorf("glob: %v", got)
	}
	if got := find("count").Signatures; !slices.Equal(got, []string{"map(string, dyn).count(string) -> int"}) {
		t.Errorf("count: %v", got)
	}
	if got := find("all").Signatures; !slices.Equal(got, []string{"list.all(x, p) -> bool", "e.all(i, v, p) -> bool"}) {
		t.Errorf("all: %v", got)
	}
	for _, f := range ref.Functions {
		if isOperator(f.Name) {
			t.Errorf("operator %s listed", f.Name)
		}
	}
	i := slices.IndexFunc(ref.Variables, func(v VariableDoc) bool { return v.Name == VarItem })
	for _, want := range []string{"item.state.*", "item.prs[].checks.state", "item.pr.labels[]"} {
		if !slices.Contains(ref.Variables[i].Fields, want) {
			t.Errorf("item fields lack %s: %v", want, ref.Variables[i].Fields)
		}
	}
}
