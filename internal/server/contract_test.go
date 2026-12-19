package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/ContainerSolutions/factory/api"
	"github.com/ContainerSolutions/factory/internal/apiclient"
	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/catalog"
	"github.com/ContainerSolutions/factory/internal/controllers"
	"github.com/ContainerSolutions/factory/internal/provider"
	"github.com/ContainerSolutions/factory/internal/rules"
	"github.com/ContainerSolutions/factory/internal/store"
)

var (
	specOnce sync.Once
	specOps  map[string]api.Operation
	specErr  error
)

func spec(t *testing.T) map[string]api.Operation {
	t.Helper()
	specOnce.Do(func() {
		doc, err := api.Load(context.Background())
		if err != nil {
			specErr = err
			return
		}
		ops, err := api.Operations(doc)
		if err != nil {
			specErr = err
			return
		}
		specOps = map[string]api.Operation{}
		for _, o := range ops {
			specOps[o.ID] = o
		}
	})
	if specErr != nil {
		t.Fatal(specErr)
	}
	return specOps
}

// shapes checks responses against the spec and records which operations were checked.
type shapes struct {
	t    *testing.T
	ops  map[string]api.Operation
	seen map[string]bool
}

// check asserts the response has status and, for the operation's success status, the spec's
// media type and (for JSON) a body that validates against the response schema.
func (s *shapes) check(opID string, res *http.Response, body []byte, status int) {
	s.t.Helper()
	o, ok := s.ops[opID]
	if !ok {
		s.t.Fatalf("%s: not in the spec", opID)
	}
	if res.StatusCode != status {
		s.t.Fatalf("%s: status %d, want %d (%s)", opID, res.StatusCode, status, body)
	}
	s.seen[opID] = true
	if status != o.Status || !o.HasBody() {
		return
	}
	ct := res.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, o.ContentType) {
		s.t.Fatalf("%s: content type %q, want %s", opID, ct, o.ContentType)
	}
	if !strings.Contains(o.ContentType, "json") {
		return
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		s.t.Fatalf("%s: body is not JSON: %v (%s)", opID, err, body)
	}
	if err := o.Media.Schema.Value.VisitJSON(v, openapi3.MultiErrors(), openapi3.EnableFormatValidation()); err != nil {
		s.t.Fatalf("%s: body does not match the schema: %v\n%s", opID, err, body)
	}
}

// privateRepo is a private read repo: it gets a read-only credential of its own.
const privateRepo = "compliance-framework/private-notes"

// TestLeaseReadCredentials: the read-only credentials are copied field by field into the lease
// and, when refreshed, the heartbeat response; public read repos get none.
func TestLeaseReadCredentials(t *testing.T) {
	e := newEnv(t)
	sh := &shapes{t: t, ops: spec(t), seen: map[string]bool{}}
	agent, tok := e.register("gus", "mac1")
	e.task("tsk_1", func(t *v1alpha1.Task) { t.Spec.Credentials.Git.ReadRepos = []string{privateRepo} })
	wait := "0s"
	ls, err := e.c.LeaseTaskWithResponse(e.ctx, agent, &apiclient.LeaseTaskParams{Wait: &wait}, bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("leaseTask", ls.HTTPResponse, ls.Body, http.StatusOK)
	lease := ls.JSON200
	if len(lease.ReadCredentials) != 1 || strings.Contains(string(ls.Body), provider.Redacted) {
		t.Fatalf("lease body %s: the read credential must carry its real token", ls.Body)
	}

	// 46 minutes on, the 55m credentials have under 10 minutes left: all are re-minted.
	e.clk.Advance(46 * time.Minute)
	hb, err := e.c.HeartbeatLeaseWithResponse(e.ctx, lease.Lease.Id, apiclient.HeartbeatRequest{}, bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("heartbeatLease", hb.HTTPResponse, hb.Body, http.StatusOK)
	rc := hb.JSON200.RefreshedReadCredentials
	if hb.JSON200.RefreshedGitCredential == nil || len(rc) != 1 || rc[0].Repo != privateRepo ||
		rc[0].Token == lease.ReadCredentials[0].Token || !strings.HasPrefix(rc[0].Token, "fake-author-") ||
		!rc[0].ExpiresAt.After(lease.ReadCredentials[0].ExpiresAt) {
		t.Errorf("heartbeat %s: want the refreshed read credential", hb.Body)
	}

	// Public read repos are cloned anonymously: no read credential.
	e2 := newEnv(t)
	agent2, tok2 := e2.register("gus", "mac2")
	e2.task("tsk_2", func(t *v1alpha1.Task) {
		t.Spec.Credentials.Git.ReadRepos, t.Spec.Credentials.Git.PublicReads = []string{"compliance-framework/local-dev"}, true
	})
	ls2, err := e2.c.LeaseTaskWithResponse(e2.ctx, agent2, &apiclient.LeaseTaskParams{Wait: &wait}, bearer(tok2))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("leaseTask", ls2.HTTPResponse, ls2.Body, http.StatusOK)
	if strings.Contains(string(ls2.Body), "readCredentials") {
		t.Errorf("lease body %s: public read repos get no credential", ls2.Body)
	}
}

// TestContract runs the generated client against the server for every operation of the spec
// (except the webhook and ops routes, which TestWebhook and TestOps cover): each succeeds with
// a response the spec allows.
func TestContract(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	sh := &shapes{t: t, ops: spec(t), seen: map[string]bool{}}

	// auth
	lg, err := e.c.LoginWithResponse(ctx, &apiclient.LoginParams{ReturnTo: ptr("/board?view=all")})
	if err != nil {
		t.Fatal(err)
	}
	sh.check("login", lg.HTTPResponse, lg.Body, http.StatusFound)
	if loc := lg.HTTPResponse.Header.Get("Location"); !strings.HasPrefix(loc, e.github.URL+"/login/oauth/authorize?") ||
		!strings.Contains(loc, "client_id=client-1") || !strings.Contains(loc, "redirect_uri=") {
		t.Errorf("login location %q", loc)
	}
	state := cookieOf(t, lg.HTTPResponse.Header, "factory_oauth_state").Value
	cb, err := e.c.AuthCallbackWithResponse(ctx, &apiclient.AuthCallbackParams{Code: "code-gus", State: state},
		func(_ context.Context, r *http.Request) error {
			r.AddCookie(&http.Cookie{Name: "factory_oauth_state", Value: state})
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	sh.check("authCallback", cb.HTTPResponse, cb.Body, http.StatusFound)
	if loc := cb.HTTPResponse.Header.Get("Location"); loc != "/board?view=all" {
		t.Errorf("callback location %q, want the returnTo", loc)
	}
	gus := cookieOf(t, cb.HTTPResponse.Header, "factory_session").Value
	if c := cookieOf(t, cb.HTTPResponse.Header, "factory_oauth_state"); c == nil || c.MaxAge >= 0 {
		t.Errorf("the state cookie is not cleared: %+v", c)
	}
	me, err := e.c.GetMeWithResponse(ctx, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getMe", me.HTTPResponse, me.Body, http.StatusOK)
	if me.JSON200.Login != "gus" || !me.JSON200.IsAdmin || me.JSON200.Name == nil || *me.JSON200.Name != "GUS" {
		t.Errorf("me %+v", me.JSON200)
	}

	// agents
	_, enrollTok := e.enroll("gus", "mac1", "")
	reg, err := e.c.RegisterAgentWithResponse(ctx, apiclient.RegisterAgentRequest{
		Pool: "local", Host: "mac1", AgentVersion: "0.1.0",
		Capabilities: v1alpha1.AgentCapabilities{Harnesses: []v1alpha1.HarnessOffer{{
			Name: "codex", Auth: "subscription", Models: []string{"gpt-5-codex"}, ReasoningEffort: []string{"medium"},
		}}},
		Lending: &v1alpha1.Lending{Queues: []string{"poc"}, MaxConcurrent: 1},
	}, header(HeaderEnrollmentToken, enrollTok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("registerAgent", reg.HTTPResponse, reg.Body, http.StatusCreated)
	agent, tok := reg.JSON201.AgentId, reg.JSON201.AgentToken
	if agent != "agt_gus-mac1" {
		t.Fatalf("agent id %q", agent)
	}
	ua, err := e.c.UpdateAgentWithResponse(ctx, agent, apiclient.AgentUpdate{Phase: ptr(v1alpha1.AgentReady)}, bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("updateAgent", ua.HTTPResponse, ua.Body, http.StatusOK)
	la, err := e.c.ListAgentsWithResponse(ctx, &apiclient.ListAgentsParams{}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("listAgents", la.HTTPResponse, la.Body, http.StatusOK)
	if len(la.JSON200.Items) != 1 || la.JSON200.NextCursor != nil {
		t.Errorf("agents %+v", la.JSON200)
	}

	// leases and tasks
	wait := "0s"
	none, err := e.c.LeaseTaskWithResponse(ctx, agent, &apiclient.LeaseTaskParams{Wait: &wait}, bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	if none.StatusCode() != http.StatusNoContent {
		t.Fatalf("lease with no task: %s", none.Status())
	}
	e.task("tsk_1", func(t *v1alpha1.Task) { t.Spec.Credentials.Git.ReadRepos = []string{privateRepo} })
	ls, err := e.c.LeaseTaskWithResponse(ctx, agent, &apiclient.LeaseTaskParams{Wait: &wait}, bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("leaseTask", ls.HTTPResponse, ls.Body, http.StatusOK)
	lease := ls.JSON200
	if gc := lease.GitCredential; !strings.HasPrefix(gc.Token, "fake-author-") || gc.Repo != docsRepo || gc.Username == "" {
		t.Errorf("git credential %+v: the token must be the real one, copied field by field", gc)
	}
	if rc := lease.ReadCredentials; len(rc) != 1 || !strings.HasPrefix(rc[0].Token, "fake-author-") || rc[0].Repo != privateRepo ||
		rc[0].Token == lease.GitCredential.Token || !maps.Equal(rc[0].Permissions, map[string]string{"contents": "read"}) {
		t.Errorf("read credentials %+v: one read-only token for the private read repo", rc)
	}
	if lease.Lease.Run == nil || lease.Lease.HeartbeatEvery != "30s" || lease.Task.Metadata.ID != "tsk_1" {
		t.Errorf("lease %+v", lease.Lease)
	}
	run := *lease.Lease.Run

	gt, err := e.c.GetTaskWithResponse(ctx, "tsk_1", bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getTask", gt.HTTPResponse, gt.Body, http.StatusOK)
	if gt, err := e.c.GetTaskWithResponse(ctx, "tsk_1", session(gus)); err != nil || gt.StatusCode() != http.StatusOK {
		t.Fatalf("get task as UI: %v %s", err, gt.Status())
	}
	gp, err := e.c.GetTaskPromptWithResponse(ctx, "tsk_1", bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getTaskPrompt", gp.HTTPResponse, gp.Body, http.StatusOK)
	if string(gp.Body) != "Implement "+docsIssue+"." || gp.HTTPResponse.Header.Get("Digest") != "sha256:abc" {
		t.Errorf("prompt %q digest %q", gp.Body, gp.HTTPResponse.Header.Get("Digest"))
	}
	gs, err := e.c.GetTaskOutputSchemaWithResponse(ctx, "tsk_1", bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getTaskOutputSchema", gs.HTTPResponse, gs.Body, http.StatusOK)
	if raw := e.cat.Assets.SchemaSources["schemas/results/implement.json"]; len(raw) == 0 || !bytes.Equal(gs.Body, raw) {
		t.Errorf("output schema %s: want the catalog's bytes unchanged\n%s", gs.Body, raw)
	}
	if us, err := e.c.GetTaskOutputSchemaWithResponse(ctx, "tsk_1", session(gus)); err != nil || us.StatusCode() != http.StatusOK || !bytes.Equal(us.Body, gs.Body) {
		t.Fatalf("output schema as UI: %v %s", err, us.Status())
	}
	gc, err := e.c.GetTaskContextWithResponse(ctx, "tsk_1", 0, bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getTaskContext", gc.HTTPResponse, gc.Body, http.StatusOK)
	if c := gc.JSON200; c.Trust != "untrusted" || !strings.HasPrefix(c.Content, "`````untrusted source=\"github-public:"+docsIssue+"\" author=\"octocat\"\n") ||
		!strings.HasSuffix(c.Content, "\n`````\n") {
		t.Errorf("context %q: untrusted content must be fenced past its own backticks", c.Content)
	}
	hb, err := e.c.HeartbeatLeaseWithResponse(ctx, lease.Lease.Id, apiclient.HeartbeatRequest{
		Progress: []v1alpha1.ProgressEvent{{At: t0, Kind: "step", Message: "cloning"}},
		Usage:    &apiclient.UsageDelta{InputTokens: ptr(int64(10)), OutputTokens: ptr(int64(5))},
	}, bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("heartbeatLease", hb.HTTPResponse, hb.Body, http.StatusOK)
	if hb.JSON200.Cancel {
		t.Error("heartbeat says cancel")
	}

	// effects
	ef, err := e.c.CreateEffectWithResponse(ctx, "tsk_1", apiclient.EffectRequest{
		Op: v1alpha1.OpComment, Args: map[string]any{"body": "on it"}, IdempotencyKey: "tsk_1/comment/1",
	}, bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("createEffect", ef.HTTPResponse, ef.Body, http.StatusOK)

	// transcripts
	up, err := e.c.UploadTranscriptWithBodyWithResponse(ctx, run, "application/gzip",
		bytes.NewReader(gzipped(t, `{"type":"message"}`+"\n")), bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("uploadTranscript", up.HTTPResponse, up.Body, http.StatusOK)
	for _, as := range []apiclient.RequestEditorFn{bearer(tok), session(gus)} {
		tr, err := e.c.GetTranscriptWithResponse(ctx, run, as)
		if err != nil {
			t.Fatal(err)
		}
		sh.check("getTranscript", tr.HTTPResponse, tr.Body, http.StatusOK)
		if !bytes.Equal(tr.Body, gzipped(t, `{"type":"message"}`+"\n")) {
			t.Error("the transcript is not served back as uploaded")
		}
	}

	// environment log
	ge, err := e.c.GetEnvironmentLogWithResponse(ctx, run, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "getEnvironmentLog", ge.HTTPResponse, ge.Body, http.StatusNotFound, CodeNotFound)
	sh.check("getEnvironmentLog", ge.HTTPResponse, ge.Body, http.StatusNotFound)
	const envLog = "# environment.up\nready\n"
	ue, err := e.c.UploadEnvironmentLogWithTextBodyWithResponse(ctx, run, envLog, bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("uploadEnvironmentLog", ue.HTTPResponse, ue.Body, http.StatusOK)
	if u := ue.JSON200; u.Bytes != int64(len(envLog)) || u.EnvironmentLogRef != EnvironmentLogRefPrefix+run+".log" {
		t.Errorf("environment log upload %s", ue.Body)
	}
	ge, err = e.c.GetEnvironmentLogWithResponse(ctx, run, bearer(cliToken))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getEnvironmentLog", ge.HTTPResponse, ge.Body, http.StatusOK)
	if string(ge.Body) != envLog || !strings.HasPrefix(ge.HTTPResponse.Header.Get("Content-Type"), "text/plain") {
		t.Errorf("environment log %q (%s), want it as uploaded", ge.Body, ge.HTTPResponse.Header.Get("Content-Type"))
	}
	var withLog v1alpha1.Run
	if err := e.st.Get(ctx, store.Key{Kind: v1alpha1.KindRun, Name: run}, &withLog); err != nil || withLog.Status.EnvironmentLogRef != EnvironmentLogRefPrefix+run+".log" {
		t.Errorf("run status %+v (%v): want the environment log's ref", withLog.Status, err)
	}

	// resources
	gr, err := e.c.GetRunWithResponse(ctx, run, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getRun", gr.HTTPResponse, gr.Body, http.StatusOK)
	if len(gr.JSON200.Effects) != 1 || gr.JSON200.Run.Status.TranscriptRef == "" || len(gr.JSON200.Run.Status.Progress) != 2 {
		t.Errorf("run detail: %d effects, transcript %q, progress %v", len(gr.JSON200.Effects), gr.JSON200.Run.Status.TranscriptRef, gr.JSON200.Run.Status.Progress)
	}
	gw, err := e.c.GetWorkItemWithResponse(ctx, workItemID, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getWorkItem", gw.HTTPResponse, gw.Body, http.StatusOK)
	if len(gw.JSON200.Tasks) != 1 || len(gw.JSON200.Runs) != 1 || len(gw.JSON200.Effects) != 1 {
		t.Errorf("timeline: %d tasks, %d runs, %d effects", len(gw.JSON200.Tasks), len(gw.JSON200.Runs), len(gw.JSON200.Effects))
	}
	lw, err := e.c.ListWorkItemsWithResponse(ctx, &apiclient.ListWorkItemsParams{}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("listWorkItems", lw.HTTPResponse, lw.Body, http.StatusOK)
	lt, err := e.c.ListTasksWithResponse(ctx, &apiclient.ListTasksParams{}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("listTasks", lt.HTTPResponse, lt.Body, http.StatusOK)
	lq, err := e.c.ListQueuesWithResponse(ctx, &apiclient.ListQueuesParams{}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("listQueues", lq.HTTPResponse, lq.Body, http.StatusOK)
	if q := lq.JSON200.Items; len(q) != 1 || q[0].Running != 1 || q[0].Depth != 0 {
		t.Errorf("queues %+v", q)
	}
	lp, err := e.c.ListPoolsWithResponse(ctx, &apiclient.ListPoolsParams{}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("listPools", lp.HTTPResponse, lp.Body, http.StatusOK)
	if p := lp.JSON200.Items; len(p) != 1 || !slices.Equal(p[0].Agents, []string{agent}) {
		t.Errorf("pools %+v", p)
	}
	lpv, err := e.c.ListProvidersWithResponse(ctx, &apiclient.ListProvidersParams{}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("listProviders", lpv.HTTPResponse, lpv.Body, http.StatusOK)
	if p := lpv.JSON200.Items; len(p) != 1 || p[0].Health.Status != apiclient.ProviderHealthStatusOk {
		t.Errorf("providers %+v", p)
	}
	e.status.mu.Lock()
	e.status.st.Warnings = []catalog.Error{{Severity: catalog.SeverityWarning, Code: "unused-template", File: "templates/x.yaml", Line: 3, Message: "template x is unused"}}
	e.status.mu.Unlock()
	e.installs.gaps = []controllers.InstallationGap{{Provider: ghProvider, Identity: "reviewer", App: "ccf-factory-reviewer", Repo: "compliance-framework/local-dev"}}
	gcat, err := e.c.GetCatalogWithResponse(ctx, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getCatalog", gcat.HTTPResponse, gcat.Body, http.StatusOK)
	if c := gcat.JSON200; c.Status != apiclient.CatalogSummaryStatusLoaded || c.Sha != e.cat.SHA || c.Ref != "main" || len(c.Objects) == 0 {
		t.Errorf("catalog %+v", c)
	}
	if w := gcat.JSON200.Warnings; len(w) != 2 || *w[0].Code != "unused-template" || *w[0].Line != 3 || *w[1].Code != CodeAppNotInstalled ||
		w[1].Message != "the reviewer App (ccf-factory-reviewer) isn't installed on compliance-framework/local-dev (provider github-public): install it there" {
		t.Errorf("catalog warnings %s", gcat.Body)
	}
	gco, err := e.c.GetCatalogObjectWithResponse(ctx, apiclient.CatalogKindTaskSpec, "implement", session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getCatalogObject", gco.HTTPResponse, gco.Body, http.StatusOK)
	if ts, err := gco.JSON200.AsTaskSpec(); err != nil || ts.Metadata.Name != "implement" || ts.Kind != v1alpha1.KindTaskSpec {
		t.Errorf("catalog object %+v %v", ts, err)
	}
	lcf, err := e.c.ListCatalogFilesWithResponse(ctx, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("listCatalogFiles", lcf.HTTPResponse, lcf.Body, http.StatusOK)
	if !slices.Contains(lcf.JSON200.Items, apiclient.CatalogFileRef{Path: "prompts/implement.md.tmpl", Kind: apiclient.CatalogFileKindPrompt}) {
		t.Errorf("catalog files %+v", lcf.JSON200.Items)
	}
	gcf, err := e.c.GetCatalogFileWithResponse(ctx, &apiclient.GetCatalogFileParams{Path: "prompts/implement.md.tmpl"}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getCatalogFile", gcf.HTTPResponse, gcf.Body, http.StatusOK)
	if f, p := gcf.JSON200, e.cat.Assets.Prompts["prompts/implement.md.tmpl"]; f.Content != p.Text || f.Digest != p.Digest {
		t.Errorf("catalog file %+v", f)
	}
	lcp, err := e.c.ListCatalogPipelinesWithResponse(ctx, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("listCatalogPipelines", lcp.HTTPResponse, lcp.Body, http.StatusOK)
	if p := lcp.JSON200; p.Sha != e.cat.SHA || len(p.Items) != len(e.cat.RuleSets) {
		t.Errorf("pipelines %s", lcp.Body)
	}
	vc, err := e.c.ValidateCatalogWithResponse(ctx, apiclient.CatalogValidateRequest{Documents: []apiclient.CatalogDraft{
		{Path: "rules/new.yaml", Yaml: "kind: Rule\n"},
	}}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("validateCatalog", vc.HTTPResponse, vc.Body, http.StatusOK)
	if v := vc.JSON200; v.Valid || v.Errors == 0 || len(v.Pipelines) != 0 {
		t.Errorf("validation %s", vc.Body)
	}
	dryEvent := v1alpha1.Event{
		ID: "github-public/gh-1/0", Source: ghProvider, Type: "issue.opened", Time: t0,
		Data: v1alpha1.EventData{
			Provider: ghProvider, Repo: docsRepo,
			Actor:  &v1alpha1.Actor{ID: "github-public:gus", Tier: "maintainer"},
			Object: &v1alpha1.ObjectRef{Provider: ghProvider, Kind: "issue", Ref: "compliance-framework/docs#77"},
		},
	}
	dr, err := e.c.DryRunCatalogWithResponse(ctx, apiclient.DryRunRequest{Event: dryEvent}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("dryRunCatalog", dr.HTTPResponse, dr.Body, http.StatusOK)
	if !slices.ContainsFunc(dr.JSON200.Decisions, func(d apiclient.EvaluationDecision) bool {
		return d.Rule == "plan-maintainer-epics" && d.Action.Type == apiclient.ActionIntentTypeDispatch && d.Rail.Verdict == apiclient.EvaluationRailVerdictAllowed
	}) {
		t.Errorf("dry run decisions %s", dr.Body)
	}
	// a dry run with drafts that leave the catalog with errors: a 400 naming them.
	dd, err := e.c.DryRunCatalogWithResponse(ctx, apiclient.DryRunRequest{Event: dryEvent, Drafts: []apiclient.CatalogDraft{
		{Path: "rules/x.yaml", Yaml: "kind: Rule\n"},
	}}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "dryRunCatalog drafts", dd.HTTPResponse, dd.Body, http.StatusBadRequest, CodeInvalid)
	// the catalog reference: every kind, phase, CEL function and code, for a reader.
	cr, err := e.c.GetCatalogReferenceWithResponse(ctx, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getCatalogReference", cr.HTTPResponse, cr.Body, http.StatusOK)
	if r := cr.JSON200; r == nil || len(r.Kinds) != 9 || len(r.Phases) != 4 || len(r.Codes) == 0 || len(r.Cel.Functions) == 0 {
		t.Errorf("catalog reference %.300s", cr.Body)
	}
	// the pipelines' activity: the issue's task (dispatched above) puts it on poc-docs-epic.
	ps, err := e.c.ListPipelineSummariesWithResponse(ctx, nil, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("listPipelineSummaries", ps.HTTPResponse, ps.Body, http.StatusOK)
	if p := ps.JSON200; p == nil || p.Window != "24h" || p.Sha != e.cat.SHA || len(p.Items) != len(e.cat.RuleSets) ||
		!slices.ContainsFunc(p.Items, func(i apiclient.PipelineSummaryItem) bool {
			return i.RuleSet == "poc-docs-epic" && i.Status == apiclient.PipelineStatusActive && i.Processing == 1
		}) {
		t.Errorf("pipeline summaries %s", ps.Body)
	}
	pg, err := e.c.GetPipelineSummaryWithResponse(ctx, "poc-docs-epic", &apiclient.GetPipelineSummaryParams{
		Window: ptr(apiclient.GetPipelineSummaryParamsWindowN1h), Limit: ptr(10),
	}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getPipelineSummary", pg.HTTPResponse, pg.Body, http.StatusOK)
	if p := pg.JSON200; p == nil || p.Window != "1h" || p.Processing != 1 || len(p.TaskSpecs) != 1 || len(p.Events) == 0 || len(p.Dispatches) != 1 {
		t.Errorf("pipeline summary %s", pg.Body)
	}
	pn, err := e.c.GetPipelineSummaryWithResponse(ctx, "no-such-ruleset", nil, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "getPipelineSummary unknown", pn.HTTPResponse, pn.Body, http.StatusNotFound, CodeNotFound)
	pw, err := e.c.ListPipelineSummariesWithResponse(ctx, &apiclient.ListPipelineSummariesParams{
		Window: ptr(apiclient.ListPipelineSummariesParamsWindow("2h")),
	}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "listPipelineSummaries window", pw.HTTPResponse, pw.Body, http.StatusBadRequest, CodeInvalid)
	// The strict server doesn't enforce the spec's bounds: the handler is the only guard.
	for _, bad := range []apiclient.GetPipelineSummaryParams{
		{Limit: ptr(0)}, {Limit: ptr(-1)}, {Limit: ptr(201)},
		{Window: ptr(apiclient.GetPipelineSummaryParamsWindow("2h"))},
	} {
		pb, err := e.c.GetPipelineSummaryWithResponse(ctx, "poc-docs-epic", &bad, session(gus))
		if err != nil {
			t.Fatal(err)
		}
		wantProblem(t, fmt.Sprintf("getPipelineSummary %+v", bad), pb.HTTPResponse, pb.Body, http.StatusBadRequest, CodeInvalid)
	}
	var tasks []v1alpha1.Task
	if _, err := e.st.List(ctx, v1alpha1.KindTask, store.ListOptions{}, &tasks); err != nil || len(tasks) != 1 {
		t.Errorf("the dry run created tasks: %d %v", len(tasks), err)
	}

	// stream
	res, err := e.c.StreamEvents(ctx, &apiclient.StreamEventsParams{Topics: []string{"tasks", "runs/" + run}}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(res.Body).ReadString('\n')
	_ = res.Body.Close()
	if err != nil || line != ": connected\n" {
		t.Fatalf("stream: %q %v", line, err)
	}
	sh.check("streamEvents", res, nil, http.StatusOK)

	// complete, then a second task to abandon
	cl, err := e.c.CompleteLeaseWithResponse(ctx, lease.Lease.Id, apiclient.CompleteRequest{
		Result:        v1alpha1.Result{Task: "tsk_1", Status: v1alpha1.ResultDone, Outcome: "pr-opened", Summary: "done"},
		TranscriptRef: ptr(TranscriptRefPrefix + run + ".jsonl.gz"),
	}, bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("completeLease", cl.HTTPResponse, cl.Body, http.StatusNoContent)
	if p := e.getTask("tsk_1").Status.Phase; p != v1alpha1.TaskSucceeded {
		t.Errorf("task after complete: %s", p)
	}
	e.task("tsk_2", nil)
	l2 := e.lease(agent, tok)
	ab, err := e.c.AbandonLeaseWithResponse(ctx, l2.Lease.Id, apiclient.AbandonRequest{Reason: apiclient.AbandonRequestReasonAgentError, Message: ptr("boom")}, bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("abandonLease", ab.HTTPResponse, ab.Body, http.StatusNoContent)

	// commands
	for _, cmd := range []apiclient.Command{
		{Type: apiclient.CommandTypePause, Target: &apiclient.CommandTarget{Scope: ptr(apiclient.CommandTargetScopeQueue), Name: ptr("poc")}},
		{Type: apiclient.CommandTypeResume, Target: &apiclient.CommandTarget{Scope: ptr(apiclient.CommandTargetScopeQueue), Name: ptr("poc")}},
		{Type: apiclient.CommandTypePause, Target: &apiclient.CommandTarget{Scope: ptr(apiclient.CommandTargetScopeWorkitem), Name: ptr(workItemID)}},
		{Type: apiclient.CommandTypeCancel, Target: &apiclient.CommandTarget{Task: ptr("tsk_2")}},
		{Type: apiclient.CommandTypeRedispatch, Target: &apiclient.CommandTarget{Task: ptr("tsk_1")}, Args: &apiclient.CommandArgs{Harness: &v1alpha1.HarnessRequest{Name: "claude-code"}}},
		{Type: apiclient.CommandTypeDispatch, Args: &apiclient.CommandArgs{Event: &v1alpha1.Event{Source: ghProvider, Type: "issue.opened", Data: v1alpha1.EventData{Repo: docsRepo}}}},
		{Type: apiclient.CommandTypeResyncCatalog},
	} {
		pc, err := e.c.PostCommandWithResponse(ctx, cmd, session(gus))
		if err != nil {
			t.Fatal(err)
		}
		sh.check("postCommand", pc.HTTPResponse, pc.Body, http.StatusAccepted)
	}
	if e.status.resyncs != 1 {
		t.Errorf("resyncs %d", e.status.resyncs)
	}

	// replay: a stored event again through the rules.
	replayed := &v1alpha1.Event{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindEvent}, ID: "github-public/gh-replay", Source: ghProvider,
		Type: "issue.opened", Time: t0, Data: v1alpha1.EventData{Provider: ghProvider, Repo: docsRepo}}
	if err := e.st.Create(ctx, replayed); err != nil {
		t.Fatal(err)
	}
	rp, err := e.c.ReplayEventWithResponse(ctx, replayed.ID, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("replayEvent", rp.HTTPResponse, rp.Body, http.StatusOK)
	if rp.JSON200.Event != replayed.ID || rp.JSON200.Decisions == nil {
		t.Errorf("replay %s", rp.Body)
	}
	// An event applied to the work item whose records are gone there (aged out): 409.
	aged := &v1alpha1.Event{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindEvent}, ID: "factory/aged", Source: v1alpha1.FactoryProvider,
		Type: v1alpha1.EventFactoryWorkItemResynced, Time: t0, WorkItem: workItemID, Data: v1alpha1.EventData{Provider: v1alpha1.FactoryProvider}}
	if err := e.st.Create(ctx, aged); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Create(ctx, &controllers.EventStatus{TypeMeta: v1alpha1.TypeMeta{Kind: controllers.KindEventStatus},
		Metadata: v1alpha1.ObjectMeta{Name: aged.ID}, WorkItem: workItemID, ProcessedAt: t0}); err != nil {
		t.Fatal(err)
	}
	rp, err = e.c.ReplayEventWithResponse(ctx, aged.ID, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "replayEvent", rp.HTTPResponse, rp.Body, http.StatusConflict, CodeReplayHistoryGone)
	sh.check("replayEvent", rp.HTTPResponse, rp.Body, http.StatusConflict)
	rp, err = e.c.ReplayEventWithResponse(ctx, "github-public/gh-nope", bearer(cliToken))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "replayEvent", rp.HTTPResponse, rp.Body, http.StatusNotFound, CodeNotFound)
	sh.check("replayEvent", rp.HTTPResponse, rp.Body, http.StatusNotFound)
	// event fixtures: the event and the view its mark recorded; none recorded is a 409.
	gef, err := e.c.GetEventFixtureWithResponse(ctx, replayed.ID, bearer(cliToken))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "getEventFixture", gef.HTTPResponse, gef.Body, http.StatusConflict, CodeFixtureNotRecorded)
	sh.check("getEventFixture", gef.HTTPResponse, gef.Body, http.StatusConflict)
	evaluated := &v1alpha1.Event{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindEvent}, ID: "factory/evaluated", Source: v1alpha1.FactoryProvider,
		Type: v1alpha1.EventFactoryWorkItemResynced, Time: t0, WorkItem: workItemID, Data: v1alpha1.EventData{Provider: v1alpha1.FactoryProvider}}
	if err := e.st.Create(ctx, evaluated); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Create(ctx, &controllers.EventStatus{TypeMeta: v1alpha1.TypeMeta{Kind: controllers.KindEventStatus},
		Metadata: v1alpha1.ObjectMeta{Name: evaluated.ID}, WorkItem: workItemID, ProcessedAt: t0,
		View: &rules.WorkItemView{ID: workItemID, State: map[string]any{"review": "running"}}}); err != nil {
		t.Fatal(err)
	}
	gef, err = e.c.GetEventFixtureWithResponse(ctx, evaluated.ID, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("getEventFixture", gef.HTTPResponse, gef.Body, http.StatusOK)
	if gef.JSON200 == nil || gef.JSON200.Event.ID != evaluated.ID || gef.JSON200.WorkItem["id"] != workItemID {
		t.Errorf("event fixture %s", gef.Body)
	}
	// A view over the cap wasn't kept: 409, too large.
	large := &v1alpha1.Event{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindEvent}, ID: "factory/large", Source: v1alpha1.FactoryProvider,
		Type: v1alpha1.EventFactoryWorkItemResynced, Time: t0, WorkItem: workItemID, Data: v1alpha1.EventData{Provider: v1alpha1.FactoryProvider}}
	if err := e.st.Create(ctx, large); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Create(ctx, &controllers.EventStatus{TypeMeta: v1alpha1.TypeMeta{Kind: controllers.KindEventStatus},
		Metadata: v1alpha1.ObjectMeta{Name: large.ID}, WorkItem: workItemID, ProcessedAt: t0, ViewTooLarge: true}); err != nil {
		t.Fatal(err)
	}
	gef, err = e.c.GetEventFixtureWithResponse(ctx, large.ID, bearer(cliToken))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "getEventFixture", gef.HTTPResponse, gef.Body, http.StatusConflict, CodeFixtureTooLarge)
	gef, err = e.c.GetEventFixtureWithResponse(ctx, "github-public/gh-nope", bearer(cliToken))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "getEventFixture", gef.HTTPResponse, gef.Body, http.StatusNotFound, CodeNotFound)

	// close, then delete: a leased task refuses the delete until it is forced.
	cw, err := e.c.CloseWorkItemWithResponse(ctx, workItemID, apiclient.CloseWorkItemRequest{Reason: apiclient.CloseWorkItemRequestReasonDone, Note: ptr("fixed")}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("closeWorkItem", cw.HTTPResponse, cw.Body, http.StatusOK)
	if c := cw.JSON200.Status.Closed; c == nil || c.Reason != v1alpha1.CloseDone || c.Note != "fixed" || c.By != "github-public:gus" {
		t.Errorf("closed %s", cw.Body)
	}
	cw, err = e.c.CloseWorkItemWithResponse(ctx, workItemID, apiclient.CloseWorkItemRequest{Reason: "later"}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "closeWorkItem", cw.HTTPResponse, cw.Body, http.StatusBadRequest, CodeInvalid)
	sh.check("closeWorkItem", cw.HTTPResponse, cw.Body, http.StatusBadRequest)
	e.task("tsk_3", func(t *v1alpha1.Task) {
		t.Metadata.WorkItem = workItemID
		agent := "agt_gus-mac1"
		t.Status = &v1alpha1.TaskStatus{Phase: v1alpha1.TaskRunning, Agent: &agent}
	})
	dw, err := e.c.DeleteWorkItemWithResponse(ctx, workItemID, &apiclient.DeleteWorkItemParams{}, bearer(cliToken))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "deleteWorkItem", dw.HTTPResponse, dw.Body, http.StatusConflict, CodeTaskLeased)
	sh.check("deleteWorkItem", dw.HTTPResponse, dw.Body, http.StatusConflict)
	dw, err = e.c.DeleteWorkItemWithResponse(ctx, workItemID, &apiclient.DeleteWorkItemParams{Force: ptr(true)}, bearer(cliToken))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("deleteWorkItem", dw.HTTPResponse, dw.Body, http.StatusOK)
	if d := dw.JSON200; d.WorkItem != workItemID || d.Deleted[v1alpha1.KindWorkItem] != 1 || d.Deleted[v1alpha1.KindTask] == 0 {
		t.Errorf("deleted %s", dw.Body)
	}
	dw, err = e.c.DeleteWorkItemWithResponse(ctx, workItemID, &apiclient.DeleteWorkItemParams{}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "deleteWorkItem", dw.HTTPResponse, dw.Body, http.StatusNotFound, CodeNotFound)
	sh.check("deleteWorkItem", dw.HTTPResponse, dw.Body, http.StatusNotFound)

	// enrollments: mint, list, register with the token and then the refresh token, delete
	ce, err := e.c.CreateEnrollmentWithResponse(ctx, apiclient.EnrollmentRequest{Pool: "local", Owner: "gus", Name: "mac2"}, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("createEnrollment", ce.HTTPResponse, ce.Body, http.StatusCreated)
	le, err := e.c.ListEnrollmentsWithResponse(ctx, &apiclient.ListEnrollmentsParams{}, bearer(cliToken))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("listEnrollments", le.HTTPResponse, le.Body, http.StatusOK)
	if le.JSON200 == nil || len(le.JSON200.Items) != 2 || strings.Contains(string(le.Body), ce.JSON201.Token[4:]) {
		t.Errorf("listEnrollments: %s", le.Body)
	}
	enrolled := apiclient.RegisterAgentRequest{Pool: "local", Host: "mac2", AgentVersion: "1",
		Capabilities: v1alpha1.AgentCapabilities{Harnesses: []v1alpha1.HarnessOffer{{Name: "codex"}}}}
	re, err := e.c.RegisterAgentWithResponse(ctx, enrolled, header(HeaderEnrollmentToken, ce.JSON201.Token))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("registerAgent", re.HTTPResponse, re.Body, http.StatusCreated)
	if re.JSON201 == nil || re.JSON201.RefreshToken == nil {
		t.Fatalf("register with an enrollment token: %s", re.Body)
	}
	rr, err := e.c.RegisterAgentWithResponse(ctx, enrolled, header(HeaderAgentRefreshToken, *re.JSON201.RefreshToken))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("registerAgent", rr.HTTPResponse, rr.Body, http.StatusCreated)
	de, err := e.c.DeleteEnrollmentWithResponse(ctx, ce.JSON201.Enrollment.Id, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("deleteEnrollment", de.HTTPResponse, de.Body, http.StatusNoContent)
	de, err = e.c.DeleteEnrollmentWithResponse(ctx, ce.JSON201.Enrollment.Id, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "deleteEnrollment", de.HTTPResponse, de.Body, http.StatusNotFound, CodeNotFound)
	sh.check("deleteEnrollment", de.HTTPResponse, de.Body, http.StatusNotFound)

	// sign out, deregister
	lo, err := e.c.LogoutWithResponse(ctx, session(gus))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("logout", lo.HTTPResponse, lo.Body, http.StatusNoContent)
	if me, _ := e.c.GetMeWithResponse(ctx, session(gus)); me.StatusCode() != http.StatusUnauthorized {
		t.Errorf("me after logout: %s", me.Status())
	}
	dg, err := e.c.DeregisterAgentWithResponse(ctx, agent, bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	sh.check("deregisterAgent", dg.HTTPResponse, dg.Body, http.StatusNoContent)

	for id, o := range sh.ops {
		if o.Tags[0] == "webhooks" || o.Tags[0] == "ops" {
			continue
		}
		if !sh.seen[id] {
			t.Errorf("operation %s is not covered", id)
		}
	}
}

// TestOperationsCovered checks that every generated operation has an access policy.
func TestOperationsCovered(t *testing.T) {
	ops := spec(t)
	for id, o := range ops {
		_, ok := operations[id]
		generated := o.Tags[0] != "webhooks" && o.Tags[0] != "ops"
		if ok != generated {
			t.Errorf("operation %s: access policy %v, generated %v", id, ok, generated)
		}
	}
	for id := range operations {
		if _, ok := ops[id]; !ok {
			t.Errorf("access policy for %s, which the spec doesn't have", id)
		}
	}
	// The policies follow the spec's security requirements.
	want := map[access][]string{
		agentOnly:        {"agentToken"},
		reader:           {"cliToken", "uiSession"},
		readerOrAgent:    {"agentToken", "cliToken", "uiSession"},
		agentOrRun:       {"agentToken", "runToken"},
		readerAgentOrRun: {"agentToken", "cliToken", "runToken", "uiSession"},
		admin:            {"cliToken", "uiSession"},
		sessionOnly:      {"uiSession"},
		registration:     {"agentRefreshToken", "enrollmentToken"},
		agentOrAdmin:     {"agentToken", "cliToken", "uiSession"},
		public:           nil,
	}
	for id, acc := range operations {
		var got []string
		if sec := ops[id].Operation.Security; sec != nil {
			for _, req := range *sec {
				for name := range req {
					got = append(got, name)
				}
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want[acc]) {
			t.Errorf("operation %s: spec security %v, policy %d expects %v", id, got, acc, want[acc])
		}
	}
}
