// Package harnesstest has what the harness adapters' tests share: a recording EventSink and
// an end-to-end rig that runs the real run pipeline against an in-process smart-HTTP git
// server and dispatcher. It is imported by tests only.
package harnesstest

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ContainerSolutions/factory/internal/agent/harness"
	"github.com/ContainerSolutions/factory/internal/agent/internal/fakegateway"
	"github.com/ContainerSolutions/factory/internal/agent/pipeline"
	"github.com/ContainerSolutions/factory/internal/agent/runbundle"
	"github.com/ContainerSolutions/factory/internal/agent/runner"
	"github.com/ContainerSolutions/factory/internal/apiclient"
	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/clock"
)

// Recorder is a harness.EventSink that records what a run reported. Read its fields once
// the run has returned; safe for concurrent use while it runs.
type Recorder struct {
	mu     sync.Mutex
	Events []harness.ProgressEvent
	Usages []harness.UsageDelta
	Limits []time.Time
	Plan   []harness.PlanReading
	// OnLimit runs on RateLimited (the pipeline cancels the run there).
	OnLimit func()
}

var _ harness.EventSink = (*Recorder)(nil)

// Progress implements harness.EventSink.
func (s *Recorder) Progress(e harness.ProgressEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Events = append(s.Events, e)
}

// Usage implements harness.EventSink.
func (s *Recorder) Usage(u harness.UsageDelta) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Usages = append(s.Usages, u)
}

// PlanUsage implements harness.EventSink.
func (s *Recorder) PlanUsage(r harness.PlanReading) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Plan = append(s.Plan, r)
}

// RateLimited implements harness.EventSink.
func (s *Recorder) RateLimited(until time.Time) {
	s.mu.Lock()
	s.Limits = append(s.Limits, until)
	f := s.OnLimit
	s.mu.Unlock()
	if f != nil {
		f()
	}
}

// Tokens of the end-to-end runs: none may reach a file, a config or a command line.
const (
	GitToken   = "ghs_taskTokenNeverOnDisk0123456789"
	AgentToken = "agent-token-never-on-disk"
)

// E2E is a pipeline run with a real adapter: a smart-HTTP git server with the task repo
// acme/docs (private, GitToken) and acme/ccf-skills (three plugins, two with a "review"
// skill), and a dispatcher serving the prompt and taking the transcript.
type E2E struct {
	t      *testing.T
	git    *httptest.Server
	root   string
	disp   *httptest.Server
	prompt string
	// TaskID is the task's id; WorkRoot holds its workspace (WorkRoot/TaskID).
	TaskID   string
	WorkRoot string
	// SkillsCommit is the ccf-skills commit the task pins.
	SkillsCommit string
	// Clock, when set, is Pipeline's clock (the wall-clock limit's): default the real one.
	Clock clock.Clock

	mu          sync.Mutex
	transcripts [][]byte
	envLogs     []string
	effects     []Effect
}

// Effect is one POST /tasks/{id}/effects the dispatcher answered.
type Effect struct {
	Op   string
	Auth string // the Authorization it arrived with
}

// NewE2E starts the servers. It skips the test when git's http-backend isn't installed.
func NewE2E(t *testing.T, taskID, prompt string) *E2E {
	t.Helper()
	e := &E2E{t: t, prompt: prompt, TaskID: taskID, root: t.TempDir(), WorkRoot: filepath.Join(t.TempDir(), "work")}
	backend := filepath.Join(Git(t, ".", "--exec-path"), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("git http-backend not available: %v", err)
	}
	h := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + e.root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "HOME=" + e.root},
		InheritEnv: []string{"PATH"}, Stderr: io.Discard}
	e.git = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/acme/docs.git") {
			if u, p, ok := r.BasicAuth(); !ok || u != "x-access-token" || p != GitToken {
				w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
				http.Error(w, "auth required", http.StatusUnauthorized)
				return
			}
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(e.git.Close)
	e.addRepo("acme/docs", map[string]string{"README.md": "# docs\n", "AGENTS.md": "Docs repo.\n"})
	Git(t, e.bare("acme/docs"), "config", "http.receivepack", "true") // factory push, with the token
	e.SkillsCommit = e.addRepo("acme/ccf-skills", map[string]string{
		"ccf-docs/.claude-plugin/plugin.json":         `{"name": "ccf-docs"}`,
		"ccf-docs/skills/docs-style/SKILL.md":         "---\nname: docs-style\ndescription: style\n---\n",
		"ccf-docs/skills/docs-style/scripts/check.sh": "#!/bin/sh\necho ok\n",
		"ccf-review/.claude-plugin/plugin.json":       `{"name": "ccf-review"}`,
		"ccf-review/skills/review/SKILL.md":           "---\nname: review\ndescription: review\n---\n",
		"lisa/.claude-plugin/plugin.json":             `{"name": "lisa"}`,
		"lisa/skills/review/SKILL.md":                 "---\nname: review\ndescription: lisa review\n---\n",
	})
	e.disp = httptest.NewServer(http.HandlerFunc(e.serve))
	t.Cleanup(e.disp.Close)
	return e
}

// Git runs git in dir with a clean configuration and returns its trimmed output.
func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	home := t.TempDir()
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(home, ".gitconfig"),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// addRepo creates owner/name with files on main and returns its head.
func (e *E2E) addRepo(repo string, files map[string]string) string {
	t := e.t
	work := t.TempDir()
	Git(t, work, "init", "--quiet", "-b", "main")
	for name, body := range files {
		p := filepath.Join(work, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	Git(t, work, "add", "-A")
	Git(t, work, "commit", "--quiet", "--no-gpg-sign", "-m", "initial")
	bare := e.bare(repo)
	if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
		t.Fatal(err)
	}
	Git(t, work, "clone", "--quiet", "--bare", work, bare)
	Git(t, bare, "config", "uploadpack.allowFilter", "true")
	Git(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	return Git(t, work, "rev-parse", "HEAD")
}

// bare is repo's bare repository on the git server.
func (e *E2E) bare(repo string) string { return filepath.Join(e.root, filepath.FromSlash(repo)+".git") }

// GitURL is the git server's base URL (<base>/<owner>/<name>.git).
func (e *E2E) GitURL() string { return e.git.URL }

// DispatcherURL is the dispatcher's base URL.
func (e *E2E) DispatcherURL() string { return e.disp.URL }

// RemoteHead is branch's commit on the git server's repo, or "" when it has none.
func (e *E2E) RemoteHead(repo, branch string) string {
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	cmd.Dir = e.bare(repo)
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

// Effects are the effects the dispatcher answered, in order.
func (e *E2E) Effects() []Effect {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Effect(nil), e.effects...)
}

func (e *E2E) serve(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	switch {
	case r.Method == http.MethodPost && p == "/tasks/"+e.TaskID+"/effects":
		var req apiclient.EffectRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "not an effect", http.StatusBadRequest)
			return
		}
		e.mu.Lock()
		e.effects = append(e.effects, Effect{Op: string(req.Op), Auth: r.Header.Get("Authorization")})
		n := len(e.effects)
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apiclient.EffectResponse{EffectId: fmt.Sprintf("eff_%d", n)})
	case r.Method == http.MethodGet && strings.HasSuffix(p, "/prompt"):
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, e.prompt)
	case r.Method == http.MethodPut && strings.HasSuffix(p, "/transcript"):
		b, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.transcripts = append(e.transcripts, b)
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apiclient.TranscriptUpload{TranscriptRef: "blob://transcripts/run_1.jsonl.gz", Bytes: int64(len(b))})
	case r.Method == http.MethodPut && strings.HasSuffix(p, "/environment-log"):
		b, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.envLogs = append(e.envLogs, string(b))
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apiclient.EnvironmentLogUpload{EnvironmentLogRef: "blob://environment-logs/run_1.log", Bytes: int64(len(b))})
	default: // no output schema (404): the Result schema applies
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"status":404,"title":"not found"}`)
	}
}

// HostPipeline is supervise's host pipeline: no adapter (it only builds run bundles), the
// test binary as the agent binary (its TestMain must answer `fx git-credential`), and the
// work root WorkRoot.
func (e *E2E) HostPipeline() *pipeline.Pipeline {
	e.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		e.t.Fatal(err)
	}
	p, err := pipeline.New(pipeline.Options{
		WorkRoot: e.WorkRoot, AgentBinary: exe,
		GitBaseURL: e.git.URL, SkillsCache: filepath.Join(e.t.TempDir(), "cache"),
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

// Pipeline is the run pipeline with adapter a as `factory-agent run` builds it in a VM
// workspace (workspace-run.md), and the job it runs: job's bundle (BundleJob) gives the
// prompt, the schema and the skills; the workspace is the exact Root WorkRoot/TaskID, which
// is kept; the run's git reaches the git server only through a fake gateway that holds
// GitToken (gateway mode), with GH_TOKEN the placeholder; the transcript is kept for
// Transcript. The job returned is job without its tokens, its dispatcher client or its agent
// token, as the VM has it. The owner environment is PATH, LANG, TERM and extra (which the
// harness must not see).
func (e *E2E) Pipeline(a harness.Adapter, job *runner.Job, extra ...string) (*pipeline.Pipeline, *runner.Job) {
	e.t.Helper()
	gw := fakegateway.Start(e.t, fakegateway.Config{GitUpstream: e.git.URL,
		Repos: map[string]fakegateway.Repo{"acme/docs": {Token: GitToken, RW: true}}})
	ca := filepath.Join(e.t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, gw.CA().CertPEM(), 0o600); err != nil {
		e.t.Fatal(err)
	}
	var name string
	if h := job.Lease.Task.Spec.Harness; h != nil && h.Resolved != nil {
		name = h.Resolved.Name
	}
	b, err := runbundle.Read(e.BundleJob(job, extras(name, gw.CA().CertPEM())))
	if err != nil {
		e.t.Fatal(err)
	}
	if err := os.MkdirAll(e.WorkRoot, 0o700); err != nil {
		e.t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		e.t.Fatal(err)
	}
	p, err := pipeline.New(pipeline.Options{
		Root: filepath.Join(e.WorkRoot, e.TaskID), GitAuth: pipeline.GitAuthGateway, AgentBinary: exe,
		Adapters: map[string]harness.Adapter{a.Name(): a},
		Env: map[string]string{"HTTPS_PROXY": gw.URL(), "GIT_SSL_CAINFO": ca, "SSL_CERT_FILE": ca,
			pipeline.EnvGHToken: harness.Placeholder, "FACTORY_RUNTIME": "workspace"},
		Prompts: pipeline.BundlePrompts{B: b}, Schemas: pipeline.BundleSchemas{B: b}, Skills: pipeline.BundleSkills(b),
		Transcripts: e2eTranscripts{e}, Clock: e.Clock,
		Environ: func() []string {
			return append([]string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "TERM=dumb"}, extra...)
		},
	})
	if err != nil {
		e.t.Fatal(err)
	}
	vm := *job
	cred, reads := job.Git.Get(), job.Git.Reads()
	cred.Token = ""
	for i := range reads {
		reads[i].Token = ""
	}
	vm.Lease.GitCredential, vm.Lease.ReadCredentials = cred, reads
	vm.Git = runner.NewCredentials(cred, reads...)
	vm.API, vm.AgentToken, vm.Dispatcher = nil, nil, runbundle.DefaultDispatcherURL
	return p, &vm
}

// e2eTranscripts keeps a gateway run's transcript as the dispatcher does an upload.
type e2eTranscripts struct{ e *E2E }

func (s e2eTranscripts) Store(_ context.Context, _ *runner.Job, gz []byte) (string, error) {
	s.e.mu.Lock()
	defer s.e.mu.Unlock()
	s.e.transcripts = append(s.e.transcripts, gz)
	return "blob://transcripts/run_1.jsonl.gz", nil
}

// Job is an implement task on acme/docs (rw, GitToken) with the docs-style skill and both
// review skills, a 10-minute and 20-turn limit, the resolved harness h and outcomes.
func (e *E2E) Job(h v1alpha1.HarnessResolved, outcomes []string) *runner.Job {
	sum := sha256.Sum256([]byte(e.prompt))
	task := v1alpha1.Task{
		Metadata: v1alpha1.TaskMeta{ID: e.TaskID, WorkItem: "wi_1"},
		Spec: v1alpha1.TaskRunSpec{
			TaskSpec: v1alpha1.TaskSpecRef{Name: "implement"},
			Queue:    "poc",
			Target:   &v1alpha1.Target{Provider: "github-public", Repo: "acme/docs"},
			Harness:  &v1alpha1.TaskHarness{Resolved: &h},
			Context:  []v1alpha1.ContextItem{{Kind: "repo", Provider: "github-public", Ref: "acme/docs@main"}},
			Skills:   []v1alpha1.SkillRef{{Source: e.git.URL + "/acme/ccf-skills", Ref: "v0.8.0", Commit: e.SkillsCommit, Use: []string{"docs-style", "ccf-review:review", "lisa:review"}}},
			Prompt:   &v1alpha1.PromptRef{Ref: "api://tasks/" + e.TaskID + "/prompt", Digest: "sha256:" + hex.EncodeToString(sum[:])},
			Limits:   &v1alpha1.Limits{MaxWallClock: "10m", MaxTurns: 20},
			Output:   &v1alpha1.OutputSpec{Outcomes: outcomes},
		},
	}
	run := "run_1"
	cred := apiclient.GitCredential{Provider: "github-public", Host: "github.com", Username: "x-access-token", Token: GitToken,
		Repo: "acme/docs", Permissions: map[string]string{"contents": "write"}, ExpiresAt: time.Now().Add(time.Hour)}
	api, err := apiclient.NewClientWithResponses(e.disp.URL + "/api/v1")
	if err != nil {
		e.t.Fatal(err)
	}
	return &runner.Job{
		Lease:      apiclient.Lease{GitCredential: cred, Lease: apiclient.LeaseInfo{Id: "lse_1", Run: &run, Task: e.TaskID}, Task: task},
		Git:        runner.NewCredentials(cred),
		API:        api,
		Dispatcher: e.disp.URL,
		AgentToken: func() string { return AgentToken },
		StartedAt:  time.Now(),
	}
}

// GatewayCA stands in for the gateway CA's public half in a Bundle.
const GatewayCA = "-----BEGIN CERTIFICATE-----\nZmFrZS1nYXRld2F5LWNh\n-----END CERTIFICATE-----\n"

// CodexAccount is the account a Bundle of a codex task names.
var CodexAccount = runbundle.CodexAccount{AccountID: "acct_test", UserID: "user_test", PlanType: "pro"}

// ModelLimits are the served model's limits a Bundle of an opencode task carries.
var ModelLimits = runbundle.Model{ContextWindow: 131072, MaxOutput: 16384}

// Bundle writes the run bundle of Job(h, outcomes) with pipeline.PrepareBundle, against the
// dispatcher and the git server, into a new directory under the test's TempDir, and returns
// the directory and the job. The bundle has GatewayCA, the default dispatcher URL and, for a
// codex task, CodexAccount, for an opencode one ModelLimits.
func (e *E2E) Bundle(h v1alpha1.HarnessResolved, outcomes []string) (string, *runner.Job) {
	e.t.Helper()
	job := e.Job(h, outcomes)
	return e.BundleJob(job, extras(h.Name, []byte(GatewayCA))), job
}

// extras are the bundle extras of a task of harness name: ca, and CodexAccount or ModelLimits.
func extras(name string, ca []byte) pipeline.BundleExtras {
	x := pipeline.BundleExtras{CA: ca}
	switch name {
	case "codex":
		acct := CodexAccount
		x.Codex = &acct
	case "opencode":
		m := ModelLimits
		x.Model = &m
	}
	return x
}

// BundleJob writes job's run bundle with x, as Bundle does, and returns its directory.
func (e *E2E) BundleJob(job *runner.Job, x pipeline.BundleExtras) string {
	e.t.Helper()
	dir := filepath.Join(e.t.TempDir(), "bundle")
	if err := e.HostPipeline().PrepareBundle(context.Background(), job, dir, x); err != nil {
		e.t.Fatalf("PrepareBundle: %v", err)
	}
	return dir
}

// EnvironmentLogs are the uploaded environment logs, in order.
func (e *E2E) EnvironmentLogs() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.envLogs)
}

// Transcript is the uploaded transcript's lines; the run must have uploaded exactly one.
func (e *E2E) Transcript() []map[string]any {
	e.t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.transcripts) != 1 {
		e.t.Fatalf("%d transcript uploads", len(e.transcripts))
	}
	zr, err := gzip.NewReader(bytes.NewReader(e.transcripts[0]))
	if err != nil {
		e.t.Fatal(err)
	}
	raw, _ := io.ReadAll(zr)
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			e.t.Fatalf("transcript line %q: %v", sc.Text(), err)
		}
		out = append(out, m)
	}
	return out
}

// TranscriptTypes are the transcript lines' types, in order.
func (e *E2E) TranscriptTypes() []string {
	var types []string
	for _, l := range e.Transcript() {
		if s, ok := l["type"].(string); ok {
			types = append(types, s)
		}
	}
	return types
}

// Sink is a runner.Sink that keeps the progress the worker would send.
type Sink struct {
	mu     sync.Mutex
	events []v1alpha1.ProgressEvent
}

var _ runner.Sink = (*Sink)(nil)

// Progress implements runner.Sink.
func (s *Sink) Progress(e v1alpha1.ProgressEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
}

// Usage implements runner.Sink.
func (*Sink) Usage(runner.UsageDelta) {}

// Events is the progress so far.
func (s *Sink) Events() []v1alpha1.ProgressEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]v1alpha1.ProgressEvent(nil), s.events...)
}
