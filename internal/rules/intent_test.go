package rules

import (
	"reflect"
	"strings"
	"testing"
)

func TestRedispatchIntent(t *testing.T) {
	comments := []any{map[string]any{"author": map[string]any{"login": "octocat", "tier": "maintainer"}, "body": "yes"}}
	tests := []struct {
		name string
		tree any
		want *Redispatch
		err  string
	}{
		{"task only", map[string]any{"task": "tsk-1"}, &Redispatch{Task: "tsk-1"}, ""},
		{"text guidance", map[string]any{"task": "tsk-1", "guidance": "use v2"}, &Redispatch{Task: "tsk-1", Guidance: "use v2"}, ""},
		{"empty guidance is none", map[string]any{"task": "tsk-1", "guidance": ""}, &Redispatch{Task: "tsk-1"}, ""},
		{"comments guidance", map[string]any{"task": "tsk-1", "guidance": comments}, &Redispatch{Task: "tsk-1", Guidance: comments}, ""},
		{"no comments is none", map[string]any{"task": "tsk-1", "guidance": []any{}}, &Redispatch{Task: "tsk-1"}, ""},
		{"no task", map[string]any{"guidance": "x"}, nil, "want a task id"},
		{"task not a string", map[string]any{"task": int64(3)}, nil, "want a task id"},
		{"guidance a number", map[string]any{"task": "tsk-1", "guidance": int64(1)}, nil, "want a string or a list"},
		{"guidance a list of strings", map[string]any{"task": "tsk-1", "guidance": []any{"x"}}, nil, "want a comment map"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := redispatchIntent(tt.tree)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("err = %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
