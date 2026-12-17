package server

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ContainerSolutions/factory/internal/apiclient"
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
