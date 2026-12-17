package rules

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/catalog"
)

// TestScenarioRunsCarry: a run.json step's run joins item.runs before it is evaluated, as the
// dispatcher's view holds the run completing, and stays there for the steps after it.
func TestScenarioRunsCarry(t *testing.T) {
	rule := []byte(`kind: Rule
metadata: { name: after-work, labels: { pack: engine } }
spec:
  on: [factory.run.completed]
  where: "size(item.runs['work']) == 1 && item.lastRun('work').outcome == run.outcome"
  actions: [{ set: { work: "=item.lastRun('work').outcome" } }]
`)
	fsys := overlay(t, os.DirFS(filepath.Join(catalogDir, "engine")), fstest.MapFS{"rules/after-work.yaml": {Data: rule}})
	c, errs := catalog.LoadDir(fsys, catalog.Options{})
	if c == nil {
		t.Fatalf("load: %v", errs)
	}
	labeled := v1alpha1.Event{ID: "gh-1/0", Type: v1alpha1.EventType("issue.labeled"), Source: "gh", Time: fixedNow, Data: v1alpha1.EventData{
		Provider: "gh", Actor: &v1alpha1.Actor{ID: "gh:octocat", Tier: "maintainer"},
		Object: &v1alpha1.ObjectRef{Provider: "gh", Kind: "issue", Ref: "org/repo#5"},
		Facts:  map[string]any{"label": "factory:work"},
	}}
	s := Scenario{
		Name:     "runs",
		WorkItem: WorkItemView{ID: "wi-5", Links: []v1alpha1.Link{{Provider: "gh", Ref: "org/repo#5", Kind: "issue", Primary: true}}},
		Steps: []ScenarioStep{
			{Name: "1-labeled", Event: &labeled},
			{Name: "2-work-done", Run: &StepRun{Spec: "work", Outcome: "done"}},
		},
	}
	var after map[string]any
	var runs []RunSummary
	err := s.Walk(context.Background(), c, func(f Fixture, ev Evaluation) bool {
		if f.Event.Type == v1alpha1.EventFactoryRunCompleted {
			after, runs = ev.StateAfter, f.WorkItem.RunsBySpec["work"]
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].ID != "run-2-work-done" || runs[0].Outcome != "done" || runs[0].Status != "done" {
		t.Errorf("item.runs['work'] = %+v", runs)
	}
	if after["work"] != "done" {
		t.Errorf("after-work didn't read item.runs and item.lastRun: state after %v", after)
	}
	if len(s.WorkItem.RunsBySpec) != 0 {
		t.Errorf("Walk changed the scenario's work item: %+v", s.WorkItem.RunsBySpec)
	}
}
