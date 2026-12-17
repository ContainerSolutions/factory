package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ContainerSolutions/factory/internal/catalog"
)

// TestCatalogReference: the reference prints offline, whole or one topic, as text or JSON.
func TestCatalogReference(t *testing.T) {
	tests := []struct {
		name string
		args []string
		code int
		want []string // in stdout
	}{
		{"everything", []string{"catalog", "reference"}, exitValid, []string{"TaskSpec\n", "Phases", "CEL functions and macros", "CAT1202"}},
		{"a kind, with the phases", []string{"catalog", "reference", "rule"}, exitValid, []string{"spec.actions[].dispatch.taskSpec  string  required", "Names the TaskSpec of the task to create.", "gate    priority 1000 and above"}},
		{"another kind, any case", []string{"catalog", "reference", "TaskSpec"}, exitValid, []string{"spec.workspace.environmentRef  string"}},
		{"cel", []string{"catalog", "reference", "cel"}, exitValid, []string{"glob(string, string) -> bool", "item.state.*"}},
		{"one code", []string{"catalog", "reference", "cat200"}, exitValid, []string{"CAT200  error, references", "Fix: "}},
		{"json after the topic", []string{"catalog", "reference", "codes", "-o", "json"}, exitValid, []string{`"code": "CAT001"`}},
		{"json before the topic", []string{"catalog", "reference", "-o", "json", "phases"}, exitValid, []string{`"band": "100 to 999"`}},
		{"an unknown topic", []string{"catalog", "reference", "widgets"}, exitUsage, nil},
		{"a bad format", []string{"catalog", "reference", "-o", "yaml"}, exitUsage, nil},
		{"two topics", []string{"catalog", "reference", "rule", "cel"}, exitUsage, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runFactory(t, tt.args...)
			if code != tt.code {
				t.Fatalf("exit %d, want %d: %s", code, tt.code, stderr)
			}
			for _, w := range tt.want {
				if !strings.Contains(stdout, w) {
					t.Errorf("stdout lacks %q", w)
				}
			}
		})
	}
	_, stdout, _ := runFactory(t, "catalog", "reference", "-o", "json")
	var ref catalog.Reference
	if err := json.Unmarshal([]byte(stdout), &ref); err != nil || len(ref.Kinds) != 9 || len(ref.Codes) == 0 {
		t.Errorf("json: %v (%d kinds)", err, len(ref.Kinds))
	}
}
