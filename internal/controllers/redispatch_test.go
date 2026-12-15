package controllers

import (
	"strings"
	"testing"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/rules"
	"github.com/ContainerSolutions/factory/internal/store"
)

func TestRuleRedispatch(t *testing.T) {
	e := newEnv(t)
	_, plan := e.startPlan()
	finished := plan.Metadata.ID
	e.completePlan(finished)
	wi := e.workItemOf(docsRepo + "#42")

	comments := []any{
		map[string]any{"author": map[string]any{"login": "gus", "tier": "maintainer"}, "createdAt": "2026-10-16T09:00:00Z", "body": "Keep the old page."},
		map[string]any{"author": map[string]any{"login": "ana", "tier": "member"}, "createdAt": "2026-10-16T10:00:00Z", "body": "And add a redirect."},
	}
	event := func(id string, truncated bool) v1alpha1.Event {
		facts := map[string]any{"label": "needs-human", "comments": comments}
		if truncated {
			facts["truncated"] = true
		}
		return v1alpha1.Event{ID: id, Source: ghProvider, Type: v1alpha1.EventIssueUnlabeled, Data: v1alpha1.EventData{Facts: facts}}
	}
	apply := func(t *testing.T, ev v1alpha1.Event, wi *v1alpha1.WorkItem, task string, guidance any) (string, string) {
		t.Helper()
		key := "evt/" + ev.ID + "/resume/0"
		note, err := e.rule.apply.redispatch(e.ctx, &applyCtx{cat: e.cat, ev: ev, wi: wi, now: e.clk.Now()}, applied{
			ruleSet: "rs", rule: "resume", key: key, verdict: rules.Allowed(),
			action: rules.ActionIntent{Redispatch: &rules.Redispatch{Task: task, Guidance: guidance}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return note, objectID("tsk", key)
	}

	t.Run("skipped", func(t *testing.T) {
		other := *wi
		other.Metadata.Name = "wi_other"
		closed := *wi
		closed.Status = &v1alpha1.WorkItemStatus{Closed: &v1alpha1.WorkItemClosed{Reason: v1alpha1.CloseReasons()[0]}}
		tests := []struct {
			name string
			wi   *v1alpha1.WorkItem
			task string
			note string
		}{
			{"unknown task", wi, "tsk_nope", "task tsk_nope is unknown"},
			{"another work item's task", &other, finished, "belongs to another work item"},
			{"closed work item", &closed, finished, "the work item is closed"},
		}
		for i, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				note, id := apply(t, event("skip"+string(rune('a'+i)), false), tt.wi, tt.task, nil)
				if !strings.Contains(note, "skipped: ") || !strings.Contains(note, tt.note) {
					t.Errorf("note = %q, want it to say %q", note, tt.note)
				}
				if err := e.st.Get(e.ctx, store.Key{Kind: v1alpha1.KindTask, Name: id}, &v1alpha1.Task{}); err == nil {
					t.Error("a task was created")
				}
			})
		}
	})

	t.Run("the discussion becomes the new task's guidance", func(t *testing.T) {
		note, id := apply(t, event("ok", true), wi, finished, comments)
		if note != "" {
			t.Fatalf("note = %q", note)
		}
		var task v1alpha1.Task
		if err := e.st.Get(e.ctx, store.Key{Kind: v1alpha1.KindTask, Name: id}, &task); err != nil {
			t.Fatal(err)
		}
		g := task.Spec.Guidance
		if g == nil || g.Source != v1alpha1.GuidanceRule || g.By != "" {
			t.Fatalf("guidance = %+v", g)
		}
		for _, want := range []string{"Older comments were left out", "**@gus** (2026-10-16 09:00 UTC): Keep the old page.", "**@ana** (2026-10-16 10:00 UTC): And add a redirect."} {
			if !strings.Contains(g.Text, want) {
				t.Errorf("guidance lacks %q:\n%s", want, g.Text)
			}
		}
		if strings.Index(g.Text, "@gus") > strings.Index(g.Text, "@ana") {
			t.Errorf("comments out of order:\n%s", g.Text)
		}
		p := task.Metadata.Provenance
		if p == nil || p.Event != "ok" || p.RuleSet != "rs" || p.Rule != "resume" || task.Status.Phase != v1alpha1.TaskPending {
			t.Errorf("provenance %+v, status %+v", p, task.Status)
		}
		var prompt TaskPrompt
		if err := e.st.Get(e.ctx, store.Key{Kind: KindTaskPrompt, Name: id}, &prompt); err != nil || !strings.Contains(prompt.Text, "while `needs-human` was on") {
			t.Errorf("prompt %v: %q", err, prompt.Text)
		}
		// Idempotent per decision key: a retried reconcile creates nothing more.
		if note, again := apply(t, event("ok", true), wi, finished, comments); note != "" || again != id {
			t.Errorf("retry: note %q, id %s", note, again)
		}
		// The new task is Pending: redispatching it is skipped.
		if note, _ := apply(t, event("again", false), wi, id, nil); !strings.Contains(note, "skipped: task "+id+" is still active (Pending)") {
			t.Errorf("note = %q", note)
		}
	})

	t.Run("the rails suppress a redispatch while a redispatched task is active", func(t *testing.T) {
		// "ok" left a Pending plan-epic task; the rails see the item's tasks as stored.
		railsFor := func(t *testing.T, event string) *storeRails {
			t.Helper()
			r, err := newStoreRails(e.ctx, e.st, nil, railsInput{cat: e.cat, event: event, workItem: wi, tasks: e.tasks(wi.Metadata.Name), now: e.clk.Now()})
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		again := rules.ActionIntent{Redispatch: &rules.Redispatch{Task: finished}}
		for _, phase := range []v1alpha1.TaskPhase{v1alpha1.TaskPending, v1alpha1.TaskRunning} {
			redispatched := e.task(objectID("tsk", "evt/ok/resume/0"))
			redispatched.Status.Phase = phase
			if err := e.st.Update(e.ctx, redispatched); err != nil {
				t.Fatal(err)
			}
			if v := railsFor(t, "later").Check(again); v.Verdict != rules.VerdictSuppressed || v.Rail != rules.RailActiveRun {
				t.Errorf("%s: verdict %+v, want suppressed by the active run", phase, v)
			}
		}
	})

	t.Run("a deferred redispatch waits for the budget", func(t *testing.T) {
		key := "evt/budget/resume/0"
		_, err := e.rule.apply.redispatch(e.ctx, &applyCtx{cat: e.cat, ev: event("budget", false), wi: wi, now: e.clk.Now()}, applied{
			ruleSet: "rs", rule: "resume", key: key, verdict: rules.Deferred(rules.RailBudget, "queue q: spent"),
			action: rules.ActionIntent{Redispatch: &rules.Redispatch{Task: finished}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if tk := e.task(objectID("tsk", key)); tk.Status.Phase != v1alpha1.TaskPending || tk.Status.Reason != ReasonBudget {
			t.Errorf("status %+v, want Pending for the budget", tk.Status)
		}
	})

	t.Run("text guidance", func(t *testing.T) {
		_, id := apply(t, event("text", false), wi, finished, "Use the v2 layout.")
		var task v1alpha1.Task
		if err := e.st.Get(e.ctx, store.Key{Kind: v1alpha1.KindTask, Name: id}, &task); err != nil {
			t.Fatal(err)
		}
		if task.Spec.Guidance == nil || task.Spec.Guidance.Text != "Use the v2 layout." {
			t.Errorf("guidance = %+v", task.Spec.Guidance)
		}
	})
}

func TestGuidanceText(t *testing.T) {
	c := func(login, body string) any {
		return map[string]any{"author": map[string]any{"login": login}, "createdAt": "2026-10-16T09:00:00Z", "body": body}
	}
	big := strings.Repeat("x", v1alpha1.MaxGuidanceBytes/2)
	tests := []struct {
		name      string
		in        any
		truncated bool
		want      []string
		not       []string
	}{
		{"nothing", nil, false, nil, nil},
		{"text", "hi", false, []string{"hi"}, nil},
		{"empty bodies are left out", []any{c("a", " "), c("b", "yes")}, false, []string{"**@b**"}, []string{"@a"}},
		{"the provider truncated", []any{c("a", "x")}, true, []string{"Older comments were left out", "**@a**"}, nil},
		{"over the cap keeps the newest", []any{c("old", big), c("mid", big), c("new", "short")}, false,
			[]string{"Older comments were left out", "@mid", "@new"}, []string{"@old"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := guidanceText(tt.in, tt.truncated)
			if len(got) > v1alpha1.MaxGuidanceBytes {
				t.Errorf("%d bytes, over the cap", len(got))
			}
			if tt.want == nil && got != "" {
				t.Errorf("got %q, want none", got)
			}
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("lacks %q", w)
				}
			}
			for _, n := range tt.not {
				if strings.Contains(got, n) {
					t.Errorf("has %q", n)
				}
			}
		})
	}
}
