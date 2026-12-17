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

func TestCouldFireAndReadsItem(t *testing.T) {
	c := loadCatalog(t, "poc")
	const gh = "github-public"
	on := func(typ v1alpha1.EventType, kind, ref string) v1alpha1.Event {
		return v1alpha1.Event{ID: "e1", Type: typ, Source: gh, Data: v1alpha1.EventData{
			Object: &v1alpha1.ObjectRef{Provider: gh, Kind: kind, Ref: ref},
		}}
	}
	factory := v1alpha1.Event{ID: "e2", Type: v1alpha1.EventFactoryRunCompleted, Source: v1alpha1.FactoryProvider}
	linked := WorkItemView{Links: []v1alpha1.Link{{Provider: gh, Ref: "compliance-framework/docs#42", Kind: "issue"}}}
	outside := WorkItemView{Links: []v1alpha1.Link{{Provider: gh, Ref: "compliance-framework/local-dev#127", Kind: "pr"}}}

	for _, tc := range []struct {
		name               string
		ev                 v1alpha1.Event
		wi                 WorkItemView
		couldFire, readsIt bool
	}{
		// plan-maintainer-epics reads only actor.
		{name: "issue opened in scope", ev: on(v1alpha1.EventIssueOpened, "issue", "compliance-framework/docs#42"), couldFire: true},
		// review-human-prs reads item.pr.draft.
		{name: "pr opened in scope", ev: on(v1alpha1.EventPROpened, "pr", "compliance-framework/docs#50"), couldFire: true, readsIt: true},
		{name: "repo in no RuleSet's scope", ev: on(v1alpha1.EventPROpened, "pr", "compliance-framework/local-dev#127")},
		{name: "repo matched by no glob", ev: on(v1alpha1.EventIssueOpened, "issue", "compliance-framework/notmock-docs#1")},
		{name: "in scope, no rule on the type", ev: on(v1alpha1.EventPRLabeled, "pr", "compliance-framework/docs#50")},
		{name: "provider no RuleSet binds", ev: func() v1alpha1.Event {
			ev := on(v1alpha1.EventIssueOpened, "issue", "compliance-framework/docs#42")
			ev.Source, ev.Data.Object.Provider = "github-other", "github-other"
			return ev
		}()},
		{name: "factory event on a linked item", ev: factory, wi: linked, couldFire: true, readsIt: true},
		{name: "factory event on an unlinked item", ev: factory},
		{name: "factory event on an item out of scope", ev: factory, wi: outside},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := CouldFire(c, tc.ev, tc.wi); got != tc.couldFire {
				t.Errorf("CouldFire = %v, want %v", got, tc.couldFire)
			}
			if got := ReadsItem(c, tc.ev, tc.wi); got != tc.readsIt {
				t.Errorf("ReadsItem = %v, want %v", got, tc.readsIt)
			}
		})
	}
	if CouldFire(nil, factory, linked) || ReadsItem(nil, factory, linked) {
		t.Error("a nil catalog could fire")
	}
}

// A wildcard gate (on: ["*"], except) joins the candidates of every type another rule listens
// on, but never makes an event a candidate on its own.
func TestWildcardGate(t *testing.T) {
	gate := []byte(`kind: Rule
metadata: { name: gate, labels: { pack: engine } }
spec:
  providerSelector: { matchLabels: { family: github } }
  on: ["*"]
  except: [issue.unlabeled]
  priority: 1000
  final: true
  where: "has(item.state.closed)"
  actions: []
`)
	fsys := overlay(t, os.DirFS(filepath.Join(catalogDir, "engine")), fstest.MapFS{"rules/gate.yaml": {Data: gate}})
	c, errs := catalog.LoadDir(fsys, catalog.Options{})
	if c == nil {
		t.Fatalf("load: %v", errs)
	}
	ev := func(typ v1alpha1.EventType, label string) v1alpha1.Event {
		return v1alpha1.Event{ID: "e1", Type: typ, Source: "gh", Data: v1alpha1.EventData{
			Provider: "gh", Object: &v1alpha1.ObjectRef{Provider: "gh", Kind: "issue", Ref: "org/repo#5"},
			Facts: map[string]any{"label": label},
		}}
	}
	closed := WorkItemView{ID: "wi", State: map[string]any{"closed": true}}
	for _, tc := range []struct {
		name      string
		ev        v1alpha1.Event
		couldFire bool
		gated     bool // the gate matched and suppressed the rest
	}{
		{name: "a type other rules listen on", ev: ev(v1alpha1.EventIssueLabeled, "factory:link"), couldFire: true, gated: true},
		{name: "a type no other rule listens on", ev: ev(v1alpha1.EventIssueOpened, "")},
		{name: "an excepted type", ev: ev(v1alpha1.EventIssueUnlabeled, "needs-human"), couldFire: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := CouldFire(c, tc.ev, closed); got != tc.couldFire {
				t.Fatalf("CouldFire = %v, want %v", got, tc.couldFire)
			}
			out, err := (&Engine{}).Evaluate(context.Background(), c, tc.ev, closed, AllowAll)
			if err != nil {
				t.Fatal(err)
			}
			gated := len(out.Matches) > 0 && out.Matches[0].Rule == "gate" && out.Matches[0].Result == Matched
			if gated != tc.gated {
				t.Fatalf("gated = %v, want %v: %+v", gated, tc.gated, out.Matches)
			}
			for _, m := range out.Matches[min(1, len(out.Matches)):] {
				if tc.gated && m.Result != SuppressedByFinal {
					t.Errorf("%s: %s, want suppressed-by-final", m.Rule, m.Result)
				}
			}
			if tc.gated && len(out.Decisions) != 0 {
				t.Errorf("decisions %+v under a closed gate", out.Decisions)
			}
		})
	}
}
