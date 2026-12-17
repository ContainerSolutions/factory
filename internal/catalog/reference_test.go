package catalog

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestReferenceDescribed fails when a kind or any of its fields has no description: write the
// doc comment on the v1alpha1 type or field, then make schemas.
func TestReferenceDescribed(t *testing.T) {
	ref, err := BuildReference()
	if err != nil {
		t.Fatal(err)
	}
	if len(ref.Kinds) != 9 {
		t.Errorf("%d kinds", len(ref.Kinds))
	}
	for _, k := range ref.Kinds {
		if k.Description == "" {
			t.Errorf("kind %s has no description", k.Kind)
		}
		if len(k.Fields) == 0 {
			t.Errorf("kind %s has no fields", k.Kind)
		}
		for _, f := range k.Fields {
			if f.Description == "" {
				t.Errorf("%s %s has no description", k.Kind, f.Path)
			}
			if f.Type == "" || f.Type == "any" && !strings.HasSuffix(f.Path, "default") && !strings.HasSuffix(f.Path, "enum") {
				t.Errorf("%s %s: type %q", k.Kind, f.Path, f.Type)
			}
		}
	}
	for _, p := range ref.Phases {
		if p.Description == "" {
			t.Errorf("phase %s has no description", p.Name)
		}
	}
}

// TestReferenceFields checks fields as the reference shows them.
func TestReferenceFields(t *testing.T) {
	ref, err := BuildReference()
	if err != nil {
		t.Fatal(err)
	}
	field := func(kind, path string) FieldDoc {
		t.Helper()
		for _, k := range ref.Kinds {
			if k.Kind != kind {
				continue
			}
			for _, f := range k.Fields {
				if f.Path == path {
					return f
				}
			}
		}
		t.Fatalf("no field %s %s", kind, path)
		return FieldDoc{}
	}
	if f := field("Rule", "spec.actions[].dispatch.taskSpec"); !f.Required || f.Type != "string" || !strings.HasPrefix(f.Description, "TaskSpec names") {
		t.Errorf("dispatch.taskSpec: %+v", f)
	}
	if f := field("Rule", "spec.on"); !slices.Contains(f.Enum, "issue.opened") || !slices.Contains(f.Enum, "*") || !f.Required {
		t.Errorf("on: %+v", f)
	}
	if f := field("Rule", "spec.phase"); !slices.Equal(f.Enum, []string{"gate", "record", "act", "notify"}) {
		t.Errorf("phase: %+v", f)
	}
	if f := field("Rule", "spec.actions[].dispatch.harness"); f.Type != "string | object" {
		t.Errorf("harness: %+v", f)
	}
	field("Rule", "spec.actions[].dispatch.harness.config.model")
	if f := field("TaskSpec", "spec.inputs.*.type"); !slices.Contains(f.Enum, "string") {
		t.Errorf("inputs type: %+v", f)
	}
	field("RuleSet", "spec.inlineRules[].spec.where")
	field("Template", "spec.bodies.*.blocks")
	if f := field("RuleSet", "spec.order"); f.Required || f.Type != "integer" {
		t.Errorf("order: %+v", f)
	}
	if len(ref.Phases) != 4 || ref.Phases[0].Min == nil || ref.Phases[0].Max != nil || ref.Phases[3].Min != nil {
		t.Errorf("phases: %+v", ref.Phases)
	}
	if len(ref.Codes) != len(codeDocs) || len(ref.CEL.Functions) == 0 {
		t.Errorf("%d codes, %d CEL functions", len(ref.Codes), len(ref.CEL.Functions))
	}
}

// TestReferenceExample keeps api/examples/getCatalogReference.json the reference this binary
// builds, so factory-mock and the web app's mock serve the real one (-update rewrites it).
func TestReferenceExample(t *testing.T) {
	ref, err := BuildReference()
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.MarshalIndent(ref, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	const file = "../../api/examples/getCatalogReference.json"
	if *update {
		if err := os.WriteFile(file, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(b) {
		t.Errorf("%s is stale: go test ./internal/catalog -run TestReferenceExample -update", file)
	}
}
