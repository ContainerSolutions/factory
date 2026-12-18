package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ContainerSolutions/factory/internal/apiclient"
	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/provider"
	"github.com/ContainerSolutions/factory/internal/provider/fake"
	"github.com/ContainerSolutions/factory/internal/store"
)

// leased is an env with one agent holding the lease of task tsk_1 (after mut).
func leased(t *testing.T, mut func(*v1alpha1.Task)) (*env, string, *apiclient.Lease) {
	t.Helper()
	e := newEnv(t)
	agent, tok := e.register("gus", "mac1")
	e.task("tsk_1", mut)
	return e, tok, e.lease(agent, tok)
}

func (e *env) effect(tok string, req apiclient.EffectRequest) *apiclient.CreateEffectResponse {
	e.t.Helper()
	r, err := e.c.CreateEffectWithResponse(e.ctx, "tsk_1", req, bearer(tok))
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func TestEffectAllowList(t *testing.T) {
	e, tok, _ := leased(t, nil)
	tests := []struct {
		name   string
		req    apiclient.EffectRequest
		status int
		code   string
	}{
		{"allowed comment", apiclient.EffectRequest{Op: v1alpha1.OpComment, Args: map[string]any{"body": "hi"}, IdempotencyKey: "a"}, 200, ""},
		{"op not allowed", apiclient.EffectRequest{Op: v1alpha1.OpPRMerge, IdempotencyKey: "b"}, 403, CodeEffectNotAllowed},
		{"unknown op", apiclient.EffectRequest{Op: "rm-rf", IdempotencyKey: "c"}, 400, CodeInvalid},
		{"label in the globs", apiclient.EffectRequest{Op: v1alpha1.OpLabelAdd, Args: map[string]any{"labels": []any{"triage:bug", "docs"}}, IdempotencyKey: "d"}, 200, ""},
		{"label outside the globs", apiclient.EffectRequest{Op: v1alpha1.OpLabelAdd, Args: map[string]any{"labels": []any{"triage:bug", "wontfix"}}, IdempotencyKey: "e"}, 403, CodeLabelNotAllowed},
		{"one label outside the globs", apiclient.EffectRequest{Op: v1alpha1.OpLabelAdd, Args: map[string]any{"label": "factory:stop"}, IdempotencyKey: "f"}, 403, CodeLabelNotAllowed},
		{"label op without labels", apiclient.EffectRequest{Op: v1alpha1.OpLabelAdd, IdempotencyKey: "g"}, 400, CodeInvalid},
		{"another repo", apiclient.EffectRequest{Op: v1alpha1.OpComment, Target: ptr("compliance-framework/api#1"), IdempotencyKey: "h"}, 403, CodeTargetNotAllowed},
		{"another org's lookalike", apiclient.EffectRequest{Op: v1alpha1.OpComment, Target: ptr("compliance-framework/docs-fork#42"), IdempotencyKey: "i"}, 403, CodeTargetNotAllowed},
		{"no idempotency key", apiclient.EffectRequest{Op: v1alpha1.OpComment}, 400, CodeIdempotencyKeyRequired},
		{"a key over 200 characters", apiclient.EffectRequest{Op: v1alpha1.OpComment, IdempotencyKey: strings.Repeat("k", 201)}, 400, CodeIdempotencyKeyRequired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := e.effect(tok, tt.req)
			if tt.status == 200 {
				if r.JSON200 == nil {
					t.Fatalf("status %s: %s", r.Status(), r.Body)
				}
				return
			}
			wantProblem(t, tt.name, r.HTTPResponse, r.Body, tt.status, tt.code)
		})
	}
	// Only the two allowed effects reached the provider.
	if n := len(e.gh.Applies()); n != 2 {
		t.Errorf("%d applies, want 2", n)
	}
	if obj, _ := e.gh.Object(docsIssue); !strings.Contains(strings.Join(obj.Labels, ","), "triage:bug") {
		t.Errorf("labels %v", obj.Labels)
	}
}

// TestEffectLabelArgs: every arg that names a label an op writes (labelArgs) is checked against
// effects.labels, not only the label ops'.
func TestEffectLabelArgs(t *testing.T) {
	const docsPR = "compliance-framework/docs#50"
	e, tok, _ := leased(t, func(tk *v1alpha1.Task) {
		tk.Spec.Effects.Allow = append(tk.Spec.Effects.Allow, v1alpha1.OpPRMerge, v1alpha1.OpCreateIssue)
		tk.Spec.Effects.Labels = append(tk.Spec.Effects.Labels, "ready-to-merge")
	})
	for _, n := range []string{"50", "51", "52"} {
		if err := e.gh.Seed(provider.Observation{Ref: v1alpha1.ObjectRef{Kind: provider.KindPR, Ref: "compliance-framework/docs#" + n}, PR: &provider.PRObservation{}}); err != nil {
			t.Fatal(err)
		}
	}
	merge := func(n string, args map[string]any, key string) apiclient.EffectRequest {
		return apiclient.EffectRequest{Op: v1alpha1.OpPRMerge, Target: ptr("compliance-framework/docs#" + n), Args: args, IdempotencyKey: key}
	}
	tests := []struct {
		name   string
		req    apiclient.EffectRequest
		status int
		field  string
	}{
		{"an allowed merge label", merge("50", map[string]any{"mergeLabel": "ready-to-merge"}, "m1"), 200, ""},
		{"a merge label outside the globs", merge("51", map[string]any{"mergeLabel": "factory:stop"}, "m2"), 403, "args.mergeLabel"},
		{"a merge label as a list", merge("51", map[string]any{"mergeLabel": []any{"docs", "wontfix"}}, "m3"), 403, "args.mergeLabel"},
		{"no merge label", merge("52", map[string]any{"sha": "abc"}, "m4"), 200, ""},
		{"an empty merge label", merge("52", map[string]any{"mergeLabel": ""}, "m5"), 200, ""},
		{"create-issue with allowed labels", apiclient.EffectRequest{Op: v1alpha1.OpCreateIssue, Args: map[string]any{"title": "t", "labels": []any{"docs", "triage:i18n"}}, IdempotencyKey: "c1"}, 200, ""},
		{"create-issue with a label outside the globs", apiclient.EffectRequest{Op: v1alpha1.OpCreateIssue, Args: map[string]any{"title": "t", "labels": []any{"docs", "factory:stop"}}, IdempotencyKey: "c2"}, 403, "args.labels"},
		{"create-issue with one label as a string", apiclient.EffectRequest{Op: v1alpha1.OpCreateIssue, Args: map[string]any{"title": "t", "labels": "wontfix"}, IdempotencyKey: "c3"}, 403, "args.labels"},
		{"create-issue without labels", apiclient.EffectRequest{Op: v1alpha1.OpCreateIssue, Args: map[string]any{"title": "t"}, IdempotencyKey: "c4"}, 200, ""},
		{"pr.open with a label outside the globs", apiclient.EffectRequest{Op: v1alpha1.OpPROpen, Args: map[string]any{"head": "fx", "base": "main", "labels": []any{"automerge"}}, IdempotencyKey: "p1"}, 403, "args.labels"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := e.effect(tok, tt.req)
			if tt.status == 200 {
				if r.JSON200 == nil {
					t.Fatalf("status %s: %s", r.Status(), r.Body)
				}
				return
			}
			wantProblem(t, tt.name, r.HTTPResponse, r.Body, tt.status, CodeLabelNotAllowed)
			if p := r.ApplicationproblemJSON403; p == nil || len(p.Errors) != 1 || p.Errors[0].Field != tt.field {
				t.Errorf("field errors %s, want %s", r.Body, tt.field)
			}
		})
	}
	// Only the allowed effects reached the provider: the merge of #50 and #52 and two issues.
	var ops []string
	for _, a := range e.gh.Applies() {
		ops = append(ops, string(a.Request.Op)+" "+a.Request.Target.Ref)
	}
	want := []string{"pr.merge " + docsPR, "pr.merge compliance-framework/docs#52", "pr.merge compliance-framework/docs#52",
		"create-issue " + docsRepo, "create-issue " + docsRepo}
	if strings.Join(ops, ",") != strings.Join(want, ",") {
		t.Errorf("applies %v, want %v", ops, want)
	}
}

func TestEffectTargets(t *testing.T) {
	e, tok, _ := leased(t, nil)
	// A linked object in another repo is allowed (the work item's links).
	var wi v1alpha1.WorkItem
	if err := e.st.Get(e.ctx, store.Key{Kind: v1alpha1.KindWorkItem, Name: workItemID}, &wi); err != nil {
		t.Fatal(err)
	}
	wi.Spec.Links = append(wi.Spec.Links, v1alpha1.Link{Provider: ghProvider, Ref: "compliance-framework/api#7", Kind: provider.KindPR})
	if err := e.st.Update(e.ctx, &wi); err != nil {
		t.Fatal(err)
	}
	if err := e.gh.Seed(provider.Observation{Ref: v1alpha1.ObjectRef{Kind: provider.KindPR, Ref: "compliance-framework/api#7"}}); err != nil {
		t.Fatal(err)
	}
	if r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpComment, Target: ptr("compliance-framework/api#7"), IdempotencyKey: "linked"}); r.JSON200 == nil {
		t.Fatalf("a linked object: %s %s", r.Status(), r.Body)
	}
	// Another issue of the task's repo is allowed; pr.open targets the repo.
	if err := e.gh.Seed(provider.Observation{Ref: v1alpha1.ObjectRef{Kind: provider.KindIssue, Ref: "compliance-framework/docs#43"}}); err != nil {
		t.Fatal(err)
	}
	if r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpComment, Target: ptr("compliance-framework/docs#43"), IdempotencyKey: "same-repo"}); r.JSON200 == nil {
		t.Fatalf("same repo: %s %s", r.Status(), r.Body)
	}
	r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpPROpen, Args: map[string]any{"head": "fix", "base": "main"}, IdempotencyKey: "pr"})
	if r.JSON200 == nil || r.JSON200.Url == nil {
		t.Fatalf("pr.open: %s %s", r.Status(), r.Body)
	}
	applies := e.gh.Applies()
	last := applies[len(applies)-1].Request
	if last.Target.Ref != docsRepo || last.Identity != "author" || !strings.HasPrefix(last.IdempotencyKey, "eff_") {
		t.Errorf("pr.open request %+v", last)
	}
}

func TestEffectIdempotency(t *testing.T) {
	e, tok, l := leased(t, nil)
	req := apiclient.EffectRequest{Op: v1alpha1.OpComment, Args: map[string]any{"body": "hi"}, IdempotencyKey: "tsk_1/comment/1"}
	first := e.effect(tok, req)
	second := e.effect(tok, req)
	if first.JSON200 == nil || second.JSON200 == nil || first.JSON200.EffectId != second.JSON200.EffectId ||
		first.JSON200.Url == nil || second.JSON200.Url == nil || *first.JSON200.Url != *second.JSON200.Url {
		t.Fatalf("replay: %s / %s", first.Body, second.Body)
	}
	if n := len(e.gh.Applies()); n != 1 {
		t.Errorf("a replayed key reached the provider: %d applies", n)
	}
	var effects []v1alpha1.Effect
	if _, err := e.st.List(e.ctx, v1alpha1.KindEffect, store.ListOptions{}, &effects); err != nil || len(effects) != 1 {
		t.Fatalf("%d effects stored (%v)", len(effects), err)
	}
	if eff := effects[0]; eff.Spec.Task != "tsk_1" || eff.Metadata.Labels[LabelEffectRun] != *l.Lease.Run || eff.Status.Result.URL == "" {
		t.Errorf("effect %+v", eff)
	}
	// The same key on another task is another effect.
	if effectID("tsk_1", "k") == effectID("tsk_2", "k") {
		t.Error("keys are not scoped by task")
	}
}

func TestEffectGitSide(t *testing.T) {
	e, tok, l := leased(t, nil)
	r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpPushBranch, Args: map[string]any{"ref": "factory/tsk_1", "sha": "abc"}, IdempotencyKey: "push-1"})
	if r.JSON200 == nil || r.JSON200.Url != nil {
		t.Fatalf("push-branch: %s %s", r.Status(), r.Body)
	}
	if n := len(e.gh.Applies()); n != 0 {
		t.Errorf("a git-side op reached the provider: %d applies", n)
	}
	var eff v1alpha1.Effect
	if err := e.st.Get(e.ctx, store.Key{Kind: v1alpha1.KindEffect, Name: r.JSON200.EffectId}, &eff); err != nil {
		t.Fatal(err)
	}
	if eff.Spec.Op != v1alpha1.OpPushBranch || eff.Spec.Target.Ref != docsRepo || eff.Spec.Request["ref"] != "factory/tsk_1" {
		t.Errorf("recorded %+v", eff.Spec)
	}
	run, err := e.c.GetRunWithResponse(e.ctx, *l.Lease.Run, bearer(cliToken))
	if err != nil {
		t.Fatal(err)
	}
	p := run.JSON200.Run.Status.Progress
	if len(p) != 1 || p[0].Kind != "effect" || !strings.HasPrefix(p[0].Message, "push-branch ") {
		t.Errorf("run progress %+v", p)
	}
}

func TestEffectProviderErrors(t *testing.T) {
	const refused = "the provider refused the effect: "
	ciRerun := fmt.Errorf("ci.rerun needs the author identity's App to have Actions: write on %s: "+
		"permissions beyond the identity's installation: actions: write (granted read): %w", docsRepo, provider.ErrInvalid)
	tests := []struct {
		name   string
		err    error
		status int
		code   string
		// detail is the problem's detail; "" is none (a 5xx keeps the error in the logs).
		detail     string
		retryAfter string
	}{
		{"a retryable provider error", &provider.RetryableError{RetryAfter: 30 * time.Second, Err: fmt.Errorf("secondary rate limit")},
			http.StatusTooManyRequests, CodeProviderRetryable, "the provider is rate limiting or unavailable; retry with the same idempotency key", "30"},
		{"a refusal carries the provider's reason", ciRerun,
			http.StatusBadRequest, CodeInvalid, refused + ciRerun.Error(), ""},
		{"an unsupported op carries the provider's reason", fmt.Errorf("a channel target: %w", provider.ErrUnsupported),
			http.StatusBadRequest, CodeInvalid, refused + "a channel target: provider: unsupported", ""},
		{"a missing target carries the provider's reason", fmt.Errorf("%s#9: %w", docsRepo, provider.ErrNotFound),
			http.StatusNotFound, CodeNotFound, "the effect's target doesn't exist: " + docsRepo + "#9: provider: not found", ""},
		{"a provider failure", fmt.Errorf("boom"), http.StatusBadGateway, CodeProviderError, "", ""},
	}
	e, tok, _ := leased(t, nil)
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key := fmt.Sprintf("k%d", i)
			e.gh.FailNext(fake.MethodApply, tt.err)
			r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpComment, IdempotencyKey: key})
			wantProblem(t, tt.name, r.HTTPResponse, r.Body, tt.status, tt.code)
			var p struct {
				Detail string `json:"detail"`
			}
			if err := json.Unmarshal(r.Body, &p); err != nil {
				t.Fatal(err)
			}
			if p.Detail != tt.detail {
				t.Errorf("detail %q, want %q", p.Detail, tt.detail)
			}
			if tt.status >= 500 && strings.Contains(string(r.Body), tt.err.Error()) {
				t.Errorf("a %d shows the provider's error: %s", tt.status, r.Body)
			}
			if ra := r.HTTPResponse.Header.Get("Retry-After"); ra != tt.retryAfter {
				t.Errorf("Retry-After %q, want %q", ra, tt.retryAfter)
			}
			// Nothing was recorded: the retry with the same key applies.
			if r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpComment, IdempotencyKey: key}); r.JSON200 == nil {
				t.Fatalf("retry: %s %s", r.Status(), r.Body)
			}
		})
	}
}

func TestEffectRateLimits(t *testing.T) {
	e, tok, _ := leased(t, nil)
	for i := range MaxCommentsPerRun {
		if r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpComment, IdempotencyKey: fmt.Sprintf("c%d", i)}); r.JSON200 == nil {
			t.Fatalf("comment %d: %s %s", i, r.Status(), r.Body)
		}
	}
	r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpComment, IdempotencyKey: "one-too-many"})
	wantProblem(t, "the 21st comment of the run", r.HTTPResponse, r.Body, http.StatusTooManyRequests, CodeRateLimited)
	// A replay of a known key is still answered.
	if r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpComment, IdempotencyKey: "c0"}); r.JSON200 == nil {
		t.Fatalf("replay over the limit: %s", r.Status())
	}
	// Other effects go on, up to 60 per run.
	for i := MaxCommentsPerRun; i < MaxEffectsPerRun; i++ {
		if r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpPushBranch, IdempotencyKey: fmt.Sprintf("p%d", i)}); r.JSON200 == nil {
			t.Fatalf("effect %d: %s %s", i, r.Status(), r.Body)
		}
	}
	r = e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpPushBranch, IdempotencyKey: "p-last"})
	wantProblem(t, "the 61st effect of the run", r.HTTPResponse, r.Body, http.StatusTooManyRequests, CodeRateLimited)
}

func TestEffectWorkItemHourlyLimit(t *testing.T) {
	e, tok, _ := leased(t, nil)
	// 30 comments on the work item in the last hour, by earlier runs.
	for i := range MaxCommentsPerWorkItemHour {
		err := e.st.Create(e.ctx, &v1alpha1.Effect{
			TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindEffect},
			Metadata: v1alpha1.ObjectMeta{Name: fmt.Sprintf("eff_old%d", i), Labels: map[string]string{
				LabelEffectWorkItem: workItemID, LabelEffectRun: "run_old", LabelEffectTask: "tsk_old",
			}},
			Spec:   v1alpha1.EffectSpec{Task: "tsk_old", Op: v1alpha1.OpComment, IdempotencyKey: fmt.Sprintf("old%d", i)},
			Status: &v1alpha1.EffectStatus{At: t0.Add(-time.Duration(59-i) * time.Minute)},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpComment, IdempotencyKey: "k"})
	wantProblem(t, "the 31st comment in an hour", r.HTTPResponse, r.Body, http.StatusTooManyRequests, CodeRateLimited)
	if ra := r.HTTPResponse.Header.Get("Retry-After"); ra != "60" {
		t.Errorf("Retry-After %q, want 60 (the oldest comment leaves the window in a minute)", ra)
	}
	// Non-comment effects aren't limited by it, and a minute later the comment goes through.
	if r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpPushBranch, IdempotencyKey: "p"}); r.JSON200 == nil {
		t.Fatalf("push: %s", r.Status())
	}
	e.clk.Advance(time.Minute)
	if r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpComment, IdempotencyKey: "k"}); r.JSON200 == nil {
		t.Fatalf("a minute later: %s %s", r.Status(), r.Body)
	}
}

func TestEffectQuestionAsk(t *testing.T) {
	e, tok, l := leased(t, func(tk *v1alpha1.Task) {
		tk.Spec.Effects = &v1alpha1.EffectsPolicy{Allow: []v1alpha1.EffectOp{v1alpha1.OpQuestionAsk}}
	})
	if err := e.gh.Seed(provider.Observation{Ref: v1alpha1.ObjectRef{Kind: provider.KindIssue, Ref: docsRepo + "#43"}}); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		target *string
		args   map[string]any
		status int
	}{
		{"asked on the primary object", nil, map[string]any{"question": "Which page wins?"}, http.StatusOK},
		{"a target the agent names is ignored", ptr(docsRepo + "#43"), map[string]any{"question": "Keep the redirect?"}, http.StatusOK},
		{"no question", nil, map[string]any{}, http.StatusBadRequest},
		{"too long", nil, map[string]any{"question": strings.Repeat("q", v1alpha1.MaxQuestionBytes+1)}, http.StatusBadRequest},
	}
	var urls []string
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := e.effect(tok, apiclient.EffectRequest{Op: v1alpha1.OpQuestionAsk, Target: tt.target, Args: tt.args, IdempotencyKey: fmt.Sprintf("q%d", i)})
			if r.StatusCode() != tt.status {
				t.Fatalf("status %d, want %d: %s", r.StatusCode(), tt.status, r.Body)
			}
			if tt.status != http.StatusOK {
				return
			}
			applies := e.gh.Applies()
			req := applies[len(applies)-1].Request
			body, _ := req.Args["body"].(string)
			if req.Op != v1alpha1.OpComment || req.Target.Ref != docsIssue ||
				!strings.HasPrefix(body, "❓ **Question from the `implement` run**\n\n"+tt.args["question"].(string)) ||
				!strings.HasSuffix(body, "<!-- factory:question task=tsk_1 -->") {
				t.Errorf("provider request %+v", req)
			}
			urls = append(urls, *r.JSON200.Url)
		})
	}
	var run v1alpha1.Run
	if err := e.st.Get(e.ctx, store.Key{Kind: v1alpha1.KindRun, Name: *l.Lease.Run}, &run); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, q := range run.Status.Questions {
		if q.At.IsZero() {
			t.Errorf("question %+v has no time", q)
		}
		got = append(got, q.URL)
	}
	if strings.Join(got, " ") != strings.Join(urls, " ") || len(got) != 2 {
		t.Errorf("run questions %v, want %v", got, urls)
	}
}
