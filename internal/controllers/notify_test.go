package controllers

import (
	"reflect"
	"testing"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
)

func TestTemplateDataLinks(t *testing.T) {
	wi := &v1alpha1.WorkItem{Metadata: v1alpha1.ObjectMeta{Name: "wi_1"}}
	tests := []struct {
		name  string
		facts map[string]any
		want  map[string]any
	}{
		{"no run", map[string]any{"label": "x"}, map[string]any{"ui": "https://ui.test/workitems/wi_1"}},
		{"a run", map[string]any{"run": map[string]any{"id": "run_1"}}, map[string]any{
			"ui": "https://ui.test/workitems/wi_1", "run": "https://ui.test/runs/run_1",
			"redispatch": "https://ui.test/runs/run_1?redispatch=1",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := templateData(v1alpha1.Event{ID: "e", Data: v1alpha1.EventData{Facts: tt.facts}}, wi, "https://ui.test/")
			if got := data["links"]; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("links = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRunFactsQuestions(t *testing.T) {
	at := time.Date(2026, 10, 16, 9, 0, 0, 0, time.UTC)
	task := &v1alpha1.Task{Spec: v1alpha1.TaskRunSpec{TaskSpec: v1alpha1.TaskSpecRef{Name: "review"}}}
	tests := []struct {
		name      string
		questions []v1alpha1.QuestionRef
		want      []any
	}{
		{"none", nil, []any{}},
		{"one", []v1alpha1.QuestionRef{{URL: "https://github.test/o/r/issues/1#issuecomment-2", At: at}},
			[]any{map[string]any{"url": "https://github.test/o/r/issues/1#issuecomment-2", "at": "2026-10-16T09:00:00Z"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := &v1alpha1.Run{Metadata: v1alpha1.ObjectMeta{Name: "run_1"}, Status: &v1alpha1.RunStatus{Questions: tt.questions}}
			facts := runFacts(runSummary(task, run), "")
			got := facts["run"].(map[string]any)["questions"]
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("run.questions = %#v, want %#v", got, tt.want)
			}
		})
	}
}
