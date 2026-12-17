package catalog

import (
	"slices"
	"strings"
	"testing"
)

// TestVars: a rule's vars are expanded in its where and its "=" action values, so the pipeline
// reads through them (the outcome edge comes from run.spec inside a var) and the engine
// evaluates the expanded expressions.
func TestVars(t *testing.T) {
	c, errs := LoadDir(fsWith(map[string]string{
		"rules/run.yaml": `kind: Rule
metadata: { name: again, labels: { pack: p } }
spec:
  on: [factory.run.completed]
  vars:
    workDone: "run.spec == 'work' && run.outcome == 'done'"
    issue: run.inputs.issue
  where: "vars.workDone && item.count('work') < 3"
  actions:
    - dispatch: { taskSpec: work, queue: q, inputs: { issue: "=vars.issue" } }
`,
	}), Options{})
	if c == nil {
		t.Fatalf("load: %v", errs)
	}
	var again *EffectiveRule
	for _, r := range c.RuleSets["rs"].Rules {
		if r.Name == "again" {
			again = r
		}
	}
	if again == nil {
		t.Fatal("rule again is not in rs")
	}
	if got := again.Where.Source(); got != "(run.spec == 'work' && run.outcome == 'done') && item.count('work') < 3" {
		t.Errorf("where compiled as %q", got)
	}
	in := again.Actions[0].Tree.(map[string]any)["inputs"].(map[string]any)["issue"]
	if in != "=(run.inputs.issue)" || c.Programs["(run.inputs.issue)"] == nil {
		t.Errorf("dispatch input %v, compiled %v", in, c.Programs["(run.inputs.issue)"] != nil)
	}
	if again.Rule.Spec.Where != "vars.workDone && item.count('work') < 3" {
		t.Errorf("the rule as written changed: %q", again.Rule.Spec.Where)
	}
	ps := Pipelines(c)
	if !slices.ContainsFunc(ps[0].Edges, func(e PipelineEdge) bool {
		return e.From == "taskspec:work" && e.To == "rule:again" && e.Kind == EdgeOutcome && slices.Equal(e.Outcomes, []string{"done"})
	}) {
		t.Errorf("no outcome edge work (done) → again: %+v", ps[0].Edges)
	}
}

// TestVarsInSetValues: a set expression is checked against stateValues with its vars expanded:
// a literal written around a var, and one only the var holds.
func TestVarsInSetValues(t *testing.T) {
	for _, tc := range []struct{ name, set, vars string }{
		{"around the var", `"=vars.ok ? 'started' : 'bogus'"`, `{ ok: "actor.tier == 'maintainer'" }`},
		{"inside the var", `"=vars.v"`, `{ v: "'bogus'" }`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, errs := LoadDir(fsWith(map[string]string{
				"rules/work.yaml":  strings.Replace(base["rules/work.yaml"], "set: { work: started }", "set: { work: "+tc.set+" }", 1) + "  vars: " + tc.vars + "\n",
				"rulesets/rs.yaml": base["rulesets/rs.yaml"] + "  stateValues: { work: [started] }\n",
			}), Options{})
			if !slices.ContainsFunc(errs, func(e Error) bool { return e.Code == CodeStateValue && strings.Contains(e.Message, `"bogus"`) }) {
				t.Errorf("want CAT1002 for bogus, got %v", errs)
			}
		})
	}
}
