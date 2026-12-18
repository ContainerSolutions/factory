package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ContainerSolutions/factory/internal/apiclient"
	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/apiserver/gen"
	"github.com/ContainerSolutions/factory/internal/catalog"
)

// TestCatalogPipelines: one pipeline per RuleSet of the loaded snapshot, by name, with the
// object refs naming each object's file.
func TestCatalogPipelines(t *testing.T) {
	e := newEnv(t)
	cli := bearer(cliToken)
	r, err := e.c.ListCatalogPipelinesWithResponse(e.ctx, cli)
	if err != nil || r.JSON200 == nil {
		t.Fatalf("list: %v %s", err, r.Body)
	}
	var names []string
	for _, p := range r.JSON200.Items {
		names = append(names, p.RuleSet)
		if len(p.Rules) == 0 || len(p.Edges) == 0 || p.File == nil || !strings.HasPrefix(*p.File, "rulesets/") {
			t.Errorf("pipeline %s: %d rules, %d edges, file %v", p.RuleSet, len(p.Rules), len(p.Edges), p.File)
		}
	}
	if r.JSON200.Sha != e.cat.SHA || len(names) != len(e.cat.RuleSets) || !slices.IsSorted(names) {
		t.Errorf("pipelines %v of %s", names, r.JSON200.Sha)
	}
	c, err := e.c.GetCatalogWithResponse(e.ctx, cli)
	if err != nil || c.JSON200 == nil {
		t.Fatalf("catalog: %v", err)
	}
	for _, o := range c.JSON200.Objects {
		if o.File == nil || *o.File == "" || o.Line == nil || *o.Line == 0 {
			t.Errorf("%s %s: file %v line %v", o.Kind, o.Name, o.File, o.Line)
		}
	}
}

// TestValidateCatalog: drafts are laid over the loaded snapshot and validated; nothing is
// stored, so the live catalog is the same after.
func TestValidateCatalog(t *testing.T) {
	e := newEnv(t)
	cli := bearer(cliToken)
	const rule = "rules/docs-epic/fix-stack-review.yaml"
	orig := string(e.cat.Files[rule])
	if orig == "" {
		t.Fatalf("no %s in the test catalog", rule)
	}
	draft := func(p, y string) apiclient.CatalogDraft { return apiclient.CatalogDraft{Path: p, Yaml: y} }
	tests := []struct {
		name      string
		docs      []apiclient.CatalogDraft
		status    int
		valid     bool
		wantCode  string // a diagnostic on the draft's file, with its field
		pipelines bool
	}{
		{name: "the file unchanged", docs: []apiclient.CatalogDraft{draft(rule, orig)}, status: http.StatusOK, valid: true, pipelines: true},
		{name: "a TaskSpec typo", docs: []apiclient.CatalogDraft{draft(rule, strings.Replace(orig, "taskSpec: implement", "taskSpec: implemnt", 1))}, status: http.StatusOK, wantCode: "CAT200"},
		{name: "a new rule file", docs: []apiclient.CatalogDraft{draft("rules/docs-epic/new.yaml", strings.Replace(orig, "name: fix-stack-review", "name: fix-stack-review-again", 1))}, status: http.StatusOK, valid: true, pipelines: true},
		{name: "not YAML", docs: []apiclient.CatalogDraft{draft(rule, "kind: [")}, status: http.StatusOK, wantCode: "CAT003"},
		{name: "a prompt path", docs: []apiclient.CatalogDraft{draft("prompts/x.yaml", orig)}, status: http.StatusBadRequest},
		{name: "a fixture path", docs: []apiclient.CatalogDraft{draft("testdata/x/rule.yaml", orig)}, status: http.StatusBadRequest},
		{name: "outside the catalog", docs: []apiclient.CatalogDraft{draft("../x.yaml", orig)}, status: http.StatusBadRequest},
		{name: "a schemas directory below the top", docs: []apiclient.CatalogDraft{draft("rules/schemas/x.yaml", orig)}, status: http.StatusBadRequest},
		{name: "under a catalog file", docs: []apiclient.CatalogDraft{draft(rule+"/x.yaml", orig)}, status: http.StatusBadRequest},
		{name: "under another draft", docs: []apiclient.CatalogDraft{draft("rules/new.yaml", orig), draft("rules/new.yaml/x.yaml", orig)}, status: http.StatusBadRequest},
		{name: "not a YAML file", docs: []apiclient.CatalogDraft{draft("rules/x.json", orig)}, status: http.StatusBadRequest},
		{name: "the same path twice", docs: []apiclient.CatalogDraft{draft(rule, orig), draft(rule, orig)}, status: http.StatusBadRequest},
		{name: "no drafts", docs: []apiclient.CatalogDraft{}, status: http.StatusBadRequest},
		{name: "a draft over 256 KiB", docs: []apiclient.CatalogDraft{draft(rule, orig+"#"+strings.Repeat("x", 256<<10))}, status: http.StatusBadRequest},
		{name: "a body over the limit", docs: slices.Repeat([]apiclient.CatalogDraft{draft(rule, strings.Repeat("#", 250<<10))}, 5), status: http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := e.c.ValidateCatalogWithResponse(e.ctx, apiclient.CatalogValidateRequest{Documents: tt.docs}, cli)
			if err != nil {
				t.Fatal(err)
			}
			if r.StatusCode() != tt.status {
				t.Fatalf("status %d, want %d: %s", r.StatusCode(), tt.status, r.Body)
			}
			if tt.status != http.StatusOK {
				return
			}
			v := r.JSON200
			if v.Valid != tt.valid || v.Sha != e.cat.SHA || (len(v.Pipelines) > 0) != tt.pipelines || v.Errors+v.Warnings != len(v.Diagnostics) {
				t.Errorf("valid %v (%d errors), %d pipelines, sha %s", v.Valid, v.Errors, len(v.Pipelines), v.Sha)
			}
			if tt.wantCode != "" && !slices.ContainsFunc(v.Diagnostics, func(d apiclient.CatalogDiagnostic) bool {
				return d.Code == tt.wantCode && d.Severity == apiclient.CatalogDiagnosticSeverityError && d.File != nil && *d.File == tt.docs[0].Path
			}) {
				t.Errorf("no %s on %s: %+v", tt.wantCode, tt.docs[0].Path, v.Diagnostics)
			}
		})
	}
	if e.srv.d.Catalog.Current() != e.cat {
		t.Error("validating drafts changed the live catalog")
	}
}

// TestPipelinesRoundTrip: a catalog.Pipeline with every field set goes through the API's
// CatalogPipeline (pipelines' JSON mapping) and back with nothing lost, so the hand-written
// catalog types and the contract can't drift apart silently.
func TestPipelinesRoundTrip(t *testing.T) {
	full := catalog.Pipeline{
		RuleSet: "rs", File: "rulesets/rs.yaml", Events: []string{"issue.opened", "*"},
		Providers: []catalog.PipelineProvider{{Type: "github", Names: []string{"gh"}, Events: []string{"issue.opened", "*"}}},
		Gates:     []catalog.PipelineGate{{Name: "g", From: "base", Where: "has(item.state.closed)", Except: []string{"pr.reopened"}}},
		Rules: []catalog.PipelineRule{{
			Name: "r", Pack: "p", File: "rules/r.yaml", Line: 3, On: []string{"*"}, Except: []string{"issue.closed"},
			Where: "item.count('work') < 3", Phase: "gate", Priority: 1000, Final: true, Gate: true, Params: map[string]any{"k": "v"},
			Actions: []catalog.PipelineAction{{
				Type: "dispatch", Summary: "dispatch work", TaskSpec: "work", Queue: "q", Inputs: map[string]any{"in": "x"},
				Set: map[string]any{"s": "y"}, Template: "t", Op: "comment",
			}},
			Caps: []catalog.LoopCap{{TaskSpec: "work", Max: 3}}, From: "base",
		}},
		TaskSpecs: []catalog.PipelineTaskSpec{{Name: "work", File: "taskspecs/work.yaml", Description: "Works.", Harness: "codex", Environment: "stack", Outcomes: []string{"done"}}},
		Edges: []catalog.PipelineEdge{{
			From: "taskspec:work", To: "rule:r", Kind: catalog.EdgeOutcome, Events: []string{"factory.run.completed"}, Outcomes: []string{"done"},
			AnyRun: true, Label: "completed: done", Detail: "while work < 3",
		}},
		AlsoEvaluated: []catalog.PipelineAlsoEvaluated{{RuleSet: "flow", Rules: 3}},
		State: []catalog.PipelineStateKey{{
			Key: "work", Declared: true, Values: []string{"done"},
			Writes: []catalog.PipelineStateWrite{{Rule: "r", Value: "=run.outcome", Values: []string{"done"}}},
			Reads:  []catalog.PipelineStateRead{{Rule: "r", Op: "==", Values: []string{"done"}}},
		}},
	}
	if zero := zeroFields(reflect.ValueOf(full), "Pipeline"); len(zero) > 0 {
		t.Fatalf("set every field of the test pipeline: %v", zero)
	}
	b, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	var api gen.CatalogPipeline
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&api); err != nil {
		t.Fatalf("a catalog.Pipeline field the API's CatalogPipeline doesn't have: %v", err)
	}
	if b, err = json.Marshal(api); err != nil {
		t.Fatal(err)
	}
	var back catalog.Pipeline
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, full) {
		t.Errorf("round trip lost a field:\n got %+v\nwant %+v", back, full)
	}
}

// zeroFields names the zero-valued fields of v, through structs and the first element of
// slices.
func zeroFields(v reflect.Value, name string) []string {
	switch v.Kind() {
	case reflect.Struct:
		var out []string
		for i := range v.NumField() {
			out = append(out, zeroFields(v.Field(i), name+"."+v.Type().Field(i).Name)...)
		}
		return out
	case reflect.Slice:
		if v.Len() == 0 {
			return []string{name}
		}
		return zeroFields(v.Index(0), name+"[0]")
	default:
		if v.IsZero() {
			return []string{name}
		}
		return nil
	}
}

// TestDryRunDrafts: with drafts the event is evaluated against the catalog they make (here
// the plan rule no longer matches maintainers), without them against the loaded one; drafts
// that don't load are a 400 naming the error, and bad drafts are refused as validate refuses
// them. Nothing is stored either way.
func TestDryRunDrafts(t *testing.T) {
	e := newEnv(t)
	cli := bearer(cliToken)
	const rule = "rules/docs-epic/plan-maintainer-epics.yaml"
	orig := string(e.cat.Files[rule])
	if orig == "" {
		t.Fatalf("no %s in the test catalog", rule)
	}
	ev := v1alpha1.Event{
		Source: ghProvider, Type: "issue.opened", Time: t0,
		Data: v1alpha1.EventData{
			Provider: ghProvider, Repo: docsRepo,
			Actor:  &v1alpha1.Actor{ID: "github-public:gus", Tier: "maintainer"},
			Object: &v1alpha1.ObjectRef{Provider: ghProvider, Kind: "issue", Ref: "compliance-framework/docs#77"},
		},
	}
	plans := func(r *apiclient.DryRunCatalogResponse) bool {
		return slices.ContainsFunc(r.JSON200.Decisions, func(d apiclient.EvaluationDecision) bool { return d.Rule == "plan-maintainer-epics" })
	}
	draft := func(y string) []apiclient.CatalogDraft { return []apiclient.CatalogDraft{{Path: rule, Yaml: y}} }
	tests := []struct {
		name   string
		drafts []apiclient.CatalogDraft
		status int
		plans  bool
		msg    string // in a field error of a 400
	}{
		{name: "no drafts", status: http.StatusOK, plans: true},
		{name: "an empty list", drafts: []apiclient.CatalogDraft{}, status: http.StatusOK, plans: true},
		{name: "the file unchanged", drafts: draft(orig), status: http.StatusOK, plans: true},
		{name: "a where that drops maintainers", drafts: draft(strings.Replace(orig, "actor.tier == 'maintainer'", "actor.tier == 'nobody'", 1)), status: http.StatusOK},
		{name: "a TaskSpec typo", drafts: draft(strings.Replace(orig, "taskSpec: plan-epic", "taskSpec: plan-epik", 1)), status: http.StatusBadRequest, msg: "CAT200"},
		{name: "a fixture path", drafts: []apiclient.CatalogDraft{{Path: "testdata/x/rule.yaml", Yaml: orig}}, status: http.StatusBadRequest, msg: "not a YAML file of catalog objects"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := e.c.DryRunCatalogWithResponse(e.ctx, apiclient.DryRunRequest{Event: ev, Drafts: tt.drafts}, cli)
			if err != nil {
				t.Fatal(err)
			}
			if r.StatusCode() != tt.status {
				t.Fatalf("status %d, want %d: %s", r.StatusCode(), tt.status, r.Body)
			}
			if tt.status == http.StatusOK && plans(r) != tt.plans {
				t.Errorf("plan decision %v, want %v: %s", plans(r), tt.plans, r.Body)
			}
			if tt.msg != "" && !bytes.Contains(r.Body, []byte(tt.msg)) {
				t.Errorf("want %q in %s", tt.msg, r.Body)
			}
		})
	}
	if got := string(e.cat.Files[rule]); got != orig {
		t.Error("the loaded catalog changed")
	}

	// 25 broken documents: the 400 names 20 errors, then says there are more.
	many := []apiclient.CatalogDraft{{Path: "rules/broken.yaml", Yaml: strings.Repeat("---\nkind: Rule\n", 25)}}
	r, err := e.c.DryRunCatalogWithResponse(e.ctx, apiclient.DryRunRequest{Event: ev, Drafts: many}, cli)
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Errors []apiclient.FieldError `json:"errors"`
	}
	if err := json.Unmarshal(r.Body, &p); err != nil || r.StatusCode() != http.StatusBadRequest {
		t.Fatalf("status %d: %s (%v)", r.StatusCode(), r.Body, err)
	}
	if len(p.Errors) != maxDraftErrors+1 || !strings.HasPrefix(p.Errors[maxDraftErrors].Message, "more errors") {
		t.Errorf("%d errors, last %+v", len(p.Errors), p.Errors[len(p.Errors)-1])
	}
}

// TestCatalogEnvironmentRef: a TaskSpec on a shared Environment reads back with both its
// resolved environment and the environmentRef it names, and its pipelines name the
// Environment; the compiled TaskSpec the Tasks come from keeps no ref.
func TestCatalogEnvironmentRef(t *testing.T) {
	e := newEnv(t)
	cli := bearer(cliToken)
	const ws = "  workspace: { checkout: read-only }\n"
	src := string(e.cat.Files["taskspecs/docs-review.yaml"])
	shared, errs := catalog.LoadDir(catalog.Overlay(e.cat.Files, map[string][]byte{
		"environments/stack.yaml":    []byte("kind: Environment\nmetadata: { name: stack }\nspec: { up: \"make up\" }\n"),
		"taskspecs/docs-review.yaml": []byte(strings.Replace(src, ws, "  workspace: { checkout: read-only, environmentRef: stack }\n", 1)),
	}), catalog.Options{})
	if shared == nil || catalog.HasErrors(errs) {
		t.Fatalf("load: %v", errs)
	}
	ts := shared.TaskSpecs["docs-review"]
	e.cat.TaskSpecs["docs-review"] = ts
	r, err := e.c.GetCatalogObjectWithResponse(e.ctx, apiclient.CatalogKindTaskSpec, "docs-review", cli)
	if err != nil || r.StatusCode() != http.StatusOK {
		t.Fatalf("get: %v %s", err, r.Body)
	}
	var got struct {
		Spec struct {
			Workspace struct {
				EnvironmentRef string `json:"environmentRef"`
				Environment    struct {
					Up string `json:"up"`
				} `json:"environment"`
			} `json:"workspace"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(r.Body, &got); err != nil {
		t.Fatal(err)
	}
	if w := got.Spec.Workspace; w.EnvironmentRef != "stack" || w.Environment.Up != "make up" {
		t.Errorf("workspace %+v, want environmentRef stack and the environment", w)
	}
	if ts.Spec.Spec.Workspace.EnvironmentRef != "" {
		t.Errorf("the compiled TaskSpec got the ref %q: the Tasks would change", ts.Spec.Spec.Workspace.EnvironmentRef)
	}
	ps, err := e.c.ListCatalogPipelinesWithResponse(e.ctx, cli)
	if err != nil || ps.JSON200 == nil {
		t.Fatalf("pipelines: %v", err)
	}
	found := false
	for _, p := range ps.JSON200.Items {
		for _, s := range p.TaskSpecs {
			if s.Name == "docs-review" {
				found = true
				if s.Environment == nil || *s.Environment != "stack" {
					t.Errorf("pipeline %s: docs-review environment %v, want stack", p.RuleSet, s.Environment)
				}
			}
		}
	}
	if !found {
		t.Error("no pipeline has docs-review")
	}
}
