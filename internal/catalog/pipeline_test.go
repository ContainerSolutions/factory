package catalog

import (
	"slices"
	"strings"
	"testing"
)

func TestPipelines(t *testing.T) {
	c, errs := LoadDir(fsWith(map[string]string{
		"rulesets/rs.yaml": base["rulesets/rs.yaml"] + "  stateValues: { work: [started, done] }\n",
		"rules/run.yaml": `kind: Rule
metadata: { name: again, labels: { pack: p } }
spec:
  on: [factory.run.completed]
  where: "run.spec == 'work' && run.inputs.target == 'stack' && run.outcome == 'done' && item.count('work') < 3"
  actions:
    - set: { work: =run.outcome }
    - dispatch: { taskSpec: work, queue: q, inputs: { issue: "=run.inputs.issue", target: stack } }
---
kind: Rule
metadata: { name: any-done, labels: { pack: p } }
spec:
  on: [factory.run.completed]
  where: "run.outcome == 'done'"
  actions: [{ notify: { template: hello, to: [{ item: primary }] } }]
---
kind: Rule
metadata: { name: every-run, labels: { pack: p } }
spec:
  on: [factory.run.completed]
  where: "has(item.state.work) && item.state.work != 'done'"
  actions: [{ notify: { template: hello, to: [{ item: primary }] } }]
---
kind: Rule
metadata: { name: capped-open, labels: { pack: p } }
spec:
  providerSelector: { matchLabels: { family: github } }
  on: [issue.opened]
  where: "item.count('work') < 3"
  actions: [{ notify: { template: hello, to: [{ item: primary }] } }]
---
kind: Rule
metadata: { name: gate, labels: { pack: p } }
spec:
  providerSelector: { matchLabels: { family: github } }
  on: ["*"]
  except: [issue.reopened]
  priority: 1000
  final: true
  where: "has(item.state.closed)"
  actions: []
`,
	}), Options{})
	if c == nil {
		t.Fatalf("load: %v", errs)
	}
	ps := Pipelines(c)
	if len(ps) != 1 || ps[0].RuleSet != "rs" || ps[0].File != "rulesets/rs.yaml" {
		t.Fatalf("pipelines %+v", ps)
	}
	p := ps[0]
	var order []string
	for _, r := range p.Rules {
		order = append(order, r.Name)
	}
	if want := []string{"gate", "again", "any-done", "capped-open", "every-run", "work-on-issue"}; !slices.Equal(order, want) {
		t.Errorf("rules %v, want %v (evaluation order)", order, want)
	}
	if g := p.Rules[0]; !g.Gate || !g.Final || !slices.Equal(g.Except, []string{"issue.reopened"}) {
		t.Errorf("gate %+v", g)
	}
	if a := p.Rules[1]; !slices.Equal(a.Caps, []LoopCap{{TaskSpec: "work", Max: 3}}) || a.Actions[1].Summary != "dispatch work on q (target stack)" || a.Actions[0].Summary != "set work ← run.outcome" {
		t.Errorf("again %+v", a)
	}
	if !slices.Equal(p.Events, []string{"issue.opened", "factory.run.completed", "*"}) {
		t.Errorf("events %v", p.Events)
	}
	if len(p.TaskSpecs) != 1 || p.TaskSpecs[0].Name != "work" || !slices.Equal(p.TaskSpecs[0].Outcomes, []string{"done"}) {
		t.Errorf("taskSpecs %+v", p.TaskSpecs)
	}
	for _, want := range []PipelineEdge{
		{From: "event:*", To: "rule:gate", Kind: EdgeTrigger, Label: "every event except issue.reopened"},
		{From: "event:issue.opened", To: "rule:work-on-issue", Kind: EdgeTrigger, Label: "issue.opened"},
		// An event-triggered loop carries its cap too.
		{From: "event:issue.opened", To: "rule:capped-open", Kind: EdgeTrigger, Label: "issue.opened (while work < 3)"},
		{From: "rule:work-on-issue", To: "taskspec:work", Kind: EdgeDispatch, Label: "dispatch"},
		// run.spec pinned: an outcome edge, with the cap and the pinned inputs.
		{From: "taskspec:work", To: "rule:again", Kind: EdgeOutcome, Outcomes: []string{"done"}, Label: "done (while work < 3) [target=stack]"},
		// Only run.outcome pinned: from every TaskSpec that can end in it.
		{From: "taskspec:work", To: "rule:any-done", Kind: EdgeOutcome, Outcomes: []string{"done"}, Label: "done"},
		// Nothing about the run: from the event, never guessed.
		{From: "event:factory.run.completed", To: "rule:every-run", Kind: EdgeTrigger, Label: "any run"},
	} {
		if !slices.ContainsFunc(p.Edges, func(e PipelineEdge) bool {
			return e.From == want.From && e.To == want.To && e.Kind == want.Kind && slices.Equal(e.Outcomes, want.Outcomes) && e.Label == want.Label
		}) {
			t.Errorf("no edge %+v in %+v", want, p.Edges)
		}
	}
	var work *PipelineStateKey
	for i := range p.State {
		if p.State[i].Key == "work" {
			work = &p.State[i]
		}
	}
	if work == nil || !work.Declared || !slices.Equal(work.Values, []string{"started", "done"}) {
		t.Fatalf("state %+v", p.State)
	}
	if !slices.ContainsFunc(work.Writes, func(w PipelineStateWrite) bool {
		return w.Rule == "again" && w.Value == "=run.outcome" && slices.Equal(w.Values, []string{"done"})
	}) || !slices.ContainsFunc(work.Writes, func(w PipelineStateWrite) bool {
		return w.Rule == "work-on-issue" && w.Value == "started" && slices.Equal(w.Values, []string{"started"})
	}) {
		t.Errorf("writes %+v", work.Writes)
	}
	if !slices.ContainsFunc(work.Reads, func(r PipelineStateRead) bool {
		return r.Rule == "every-run" && r.Op == "!=" && slices.Equal(r.Values, []string{"done"})
	}) {
		t.Errorf("reads %+v", work.Reads)
	}
	if Pipelines(nil) != nil {
		t.Error("Pipelines(nil)")
	}
}

// TestOverlay: the snapshot keeps every file as written (comments included), and a draft laid
// over them is validated with the rest of the catalog.
func TestOverlay(t *testing.T) {
	commented := "# why this rule exists\n" + base["rules/work.yaml"]
	c, errs := LoadDir(fsWith(map[string]string{"rules/work.yaml": commented}), Options{})
	if c == nil {
		t.Fatalf("load: %v", errs)
	}
	if got := string(c.Files["rules/work.yaml"]); got != commented {
		t.Errorf("Files[rules/work.yaml] = %q", got)
	}
	tests := []struct {
		name   string
		drafts map[string]string
		code   string // the error the draft brings, or "" when it validates
	}{
		{"unchanged", nil, ""},
		{"a typo in a replaced file", map[string]string{"rules/work.yaml": strings.Replace(commented, "taskSpec: work", "taskSpec: missing", 1)}, CodeUnknownTaskSpec},
		{"a new file", map[string]string{"rules/new.yaml": runRule(`run.spec == 'work' && run.outcome == 'dnoe'`)}, CodeRunOutcome},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			drafts := map[string][]byte{}
			for p, s := range tt.drafts {
				drafts[p] = []byte(s)
			}
			got, errs := LoadDir(Overlay(c.Files, drafts), Options{})
			if tt.code == "" {
				if got == nil || HasErrors(errs) {
					t.Fatalf("errors %v", errs)
				}
				return
			}
			if got != nil || !slices.ContainsFunc(errs, func(e Error) bool { return e.Code == tt.code && strings.HasPrefix(e.Field, "spec.") }) {
				t.Errorf("want %s with its field, got %v", tt.code, errs)
			}
		})
	}
}

// TestPipelinesFromOverlappingRuleSets: a pipeline draws the rules of its base RuleSets (they
// select a gate and cover its scope), marked with their RuleSet, in the engine's order (phase
// and priority, RuleSet order, RuleSet name, rule name), each rule once, and leaves their
// state out of its state machine; another overlapping flow is one alsoEvaluated entry.
func TestPipelinesFromOverlappingRuleSets(t *testing.T) {
	c, errs := LoadDir(fsWith(map[string]string{
		"rules/shared.yaml": `kind: Rule
metadata: { name: gate, labels: { pack: shared } }
spec:
  providerSelector: { matchLabels: { family: github } }
  on: ["*"]
  priority: 1000
  final: true
  where: "has(item.state.closed)"
  actions: []
---
kind: Rule
metadata: { name: mark, labels: { pack: shared } }
spec:
  on: [factory.run.completed]
  where: "run.outcome == 'done'"
  actions: [{ set: { marked: true } }]
`,
		"rulesets/base.yaml": `kind: RuleSet
metadata: { name: base }
spec:
  providerSelector: { matchLabels: { family: github } }
  scope: { repos: ["org/*"] }
  rules: { selector: { matchLabels: { pack: shared } } }
  stateKeys: [marked]
`,
		"rulesets/other.yaml": `kind: RuleSet
metadata: { name: other }
spec:
  providerSelector: { matchLabels: { family: github } }
  scope: { repos: ["elsewhere/*"] }
  rules: { selector: { matchLabels: { pack: shared } } }
  stateKeys: [marked]
`,
		"rules/early.yaml": `kind: Rule
metadata: { name: tell, labels: { pack: early } }
spec:
  providerSelector: { matchLabels: { family: github } }
  on: [issue.opened]
  phase: notify
  actions: [{ notify: { template: hello, to: [{ item: primary }] } }]
---
kind: Rule
metadata: { name: zz-first, labels: { pack: early } }
spec:
  providerSelector: { matchLabels: { family: github } }
  on: [issue.opened]
  phase: act
  actions: [{ notify: { template: hello, to: [{ item: primary }] } }]
`,
		"rulesets/zz.yaml": `kind: RuleSet
metadata: { name: zz }
spec:
  order: -1
  providerSelector: { matchLabels: { family: github } }
  scope: { repos: ["org/*"] }
  rules: { selector: { matchLabels: { pack: early } } }
`,
	}), Options{})
	if c == nil {
		t.Fatalf("load: %v", errs)
	}
	byName := map[string]Pipeline{}
	for _, p := range Pipelines(c) {
		byName[p.RuleSet] = p
	}
	rules := func(p Pipeline) []string {
		var out []string
		for _, r := range p.Rules {
			out = append(out, string(r.Phase)+" "+r.Name+"<"+r.From)
		}
		return out
	}
	// rs and zz are two flows on org/*: neither borrows the other's rules, each lists the
	// other once, and both borrow base's (it selects the gate and covers org/*).
	rs, zz := byName["rs"], byName["zz"]
	if got, want := rules(rs), []string{"gate gate<base", "act mark<base", "act work-on-issue<"}; !slices.Equal(got, want) {
		t.Errorf("rs rules %v, want %v", got, want)
	}
	if want := []PipelineAlsoEvaluated{{RuleSet: "zz", Rules: 2}}; !slices.Equal(rs.AlsoEvaluated, want) {
		t.Errorf("rs alsoEvaluated %+v, want %+v", rs.AlsoEvaluated, want)
	}
	// zz's order -1 puts its act rule before base's, despite the names; notify comes last.
	if got, want := rules(zz), []string{"gate gate<base", "act zz-first<", "act mark<base", "notify tell<"}; !slices.Equal(got, want) {
		t.Errorf("zz rules %v, want %v", got, want)
	}
	if want := []PipelineAlsoEvaluated{{RuleSet: "rs", Rules: 1}}; !slices.Equal(zz.AlsoEvaluated, want) {
		t.Errorf("zz alsoEvaluated %+v, want %+v", zz.AlsoEvaluated, want)
	}
	if b := byName["base"]; len(b.AlsoEvaluated) != 2 || slices.ContainsFunc(b.Rules, func(r PipelineRule) bool { return r.From != "" }) {
		t.Errorf("base borrows from its flows: rules %v, alsoEvaluated %+v", rules(b), b.AlsoEvaluated)
	}
	if !slices.Contains(rs.Events, "*") {
		t.Errorf("events %v: no wildcard for base's gate", rs.Events)
	}
	for _, s := range rs.State {
		if s.Key == "marked" {
			t.Errorf("state %+v: base's key in rs's state machine", s)
		}
	}
	if !slices.ContainsFunc(rs.Edges, func(e PipelineEdge) bool { return e.To == "rule:gate" }) {
		t.Errorf("edges %+v: none to base's gate", rs.Edges)
	}
}
