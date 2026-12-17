package workspace

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ContainerSolutions/factory/internal/agent/config"
	"github.com/ContainerSolutions/factory/internal/agent/gateway"
	"github.com/ContainerSolutions/factory/internal/agent/gateway/ca"
	"github.com/ContainerSolutions/factory/internal/agent/gateway/chatgpt"
	"github.com/ContainerSolutions/factory/internal/agent/gateway/policy"
	"github.com/ContainerSolutions/factory/internal/agent/gitcred"
	"github.com/ContainerSolutions/factory/internal/agent/harness"
	"github.com/ContainerSolutions/factory/internal/agent/harness/fake"
	"github.com/ContainerSolutions/factory/internal/agent/harness/harnesstest"
	"github.com/ContainerSolutions/factory/internal/agent/login"
	"github.com/ContainerSolutions/factory/internal/agent/runbundle"
	"github.com/ContainerSolutions/factory/internal/agent/runner"
	"github.com/ContainerSolutions/factory/internal/apiclient"
	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/clock"
)

// TestMain answers `fx git-credential`: PrepareBundle's skills fetch runs the test binary as
// the credential helper.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "fx" && os.Args[2] == "git-credential" {
		if err := gitcred.Helper(context.Background(), os.Args[3:], os.Stdin, os.Stdout, os.Getenv(gitcred.EnvSocket)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(5)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

const (
	wsTaskID = "tsk_ws1"
	// claudeToken, codexToken and openCodeKey are the owner's logins: never in the bundle or
	// the transcript.
	claudeToken = "claude-oauth-login-never-in-a-vm-0123"
	codexToken  = "codex-access-login-never-in-a-vm-0123"
	openCodeKey = "spark-vllm-key-never-in-a-vm-0123"
)

// The VM's addresses: the gateway listens on loopback, and the VM's address is one the agent
// host doesn't have (TEST-NET-1), so the test's own connections are refused peers.
var (
	vmAddr = netip.MustParseAddr("192.0.2.10")
	gwAddr = netip.MustParseAddr("127.0.0.1")
)

// vmScript is what the fake VM does when factory-agent run is exec'd: vm is its file system
// root, out its /work/out, events its stdout.
type vmScript func(ctx context.Context, r *rig, out string, events *runbundle.Encoder) error

// fakeDriver is an in-process workspace.Driver: each workspace is a directory under root,
// Exec runs the rig's script, and every call is recorded.
type fakeDriver struct {
	r    *rig
	root string

	mu    sync.Mutex
	calls []string
	argv  []string
	spec  Spec // Create's
}

func (d *fakeDriver) record(op, name string) error {
	d.mu.Lock()
	d.calls = append(d.calls, op)
	d.mu.Unlock()
	return ValidName(name)
}

func (d *fakeDriver) Calls() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.calls)
}

func (d *fakeDriver) vm(name, p string) string {
	return filepath.Join(d.root, name, filepath.FromSlash(p))
}

func (d *fakeDriver) Create(_ context.Context, name string, spec Spec) error {
	if err := d.record("create", name); err != nil {
		return err
	}
	d.mu.Lock()
	d.spec = spec
	d.mu.Unlock()
	return os.MkdirAll(d.vm(name, "/work"), 0o700)
}

func (d *fakeDriver) Start(_ context.Context, name string) (Network, error) {
	return Network{VM: vmAddr, Gateway: gwAddr}, d.record("start", name)
}

func (d *fakeDriver) Put(_ context.Context, name, src, dst string) error {
	if err := d.record("put", name); err != nil {
		return err
	}
	return copyTree(src, d.vm(name, dst))
}

func (d *fakeDriver) Exec(ctx context.Context, name string, argv []string, _ io.Reader, stdout, _ io.Writer) error {
	if err := d.record("exec", name); err != nil {
		return err
	}
	d.mu.Lock()
	d.argv = slices.Clone(argv)
	d.mu.Unlock()
	out := d.vm(name, VMOutDir)
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	return d.r.script(ctx, d.r, out, runbundle.NewEncoder(stdout, time.Now))
}

// fakeMaxGet caps what the fake's Get copies, as tart's MaxGet does.
const fakeMaxGet = 1 << 20

// Get copies src, or only its named files (a missing one skipped), and fails over fakeMaxGet.
func (d *fakeDriver) Get(_ context.Context, name, src, dst string, files ...string) error {
	if err := d.record("get", name); err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return errors.New("get: dst exists")
	}
	from := d.vm(name, src)
	if len(files) == 0 {
		if err := copyTree(from, dst); err != nil {
			return err
		}
	} else {
		if err := os.Mkdir(dst, 0o700); err != nil {
			return err
		}
		for _, f := range files {
			if _, err := os.Lstat(filepath.Join(from, f)); errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err := copyTree(filepath.Join(from, f), filepath.Join(dst, f)); err != nil {
				return err
			}
		}
	}
	var size int64
	_ = filepath.WalkDir(dst, func(_ string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			if fi, err := e.Info(); err == nil {
				size += fi.Size()
			}
		}
		return nil
	})
	if size > fakeMaxGet {
		_ = os.RemoveAll(dst)
		return fmt.Errorf("%s: getting %s: more than %d bytes", name, src, fakeMaxGet)
	}
	return nil
}

func (d *fakeDriver) Stop(_ context.Context, name string) error    { return d.record("stop", name) }
func (d *fakeDriver) Destroy(_ context.Context, name string) error { return d.record("destroy", name) }
func (d *fakeDriver) List(context.Context) ([]string, error)       { return nil, nil }

// copyTree copies src to dst, symlinks as symlinks (Get's hostile cases).
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		switch {
		case e.IsDir():
			return os.MkdirAll(to, 0o700)
		case e.Type()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(l, to)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(to, b, 0o600)
	})
}

// sink keeps what the runner relays.
type sink struct {
	mu       sync.Mutex
	progress []v1alpha1.ProgressEvent
	usage    runner.UsageDelta
}

func (s *sink) Progress(e v1alpha1.ProgressEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.progress = append(s.progress, e)
}

func (s *sink) Usage(u runner.UsageDelta) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage.InputTokens += u.InputTokens
	s.usage.OutputTokens += u.OutputTokens
}

// rig is one workspace run: harnesstest's dispatcher and git server (the bundle's sources and
// the transcript's upload), the host pipeline, the fake driver and the real gateway on
// loopback.
type rig struct {
	t      *testing.T
	e      *harnesstest.E2E
	job    *runner.Job
	state  string
	driver *fakeDriver
	sink   *sink
	script vmScript
	opts   RunnerOptions

	mu     sync.Mutex
	gwAddr string         // the gateway's real listener
	gwCfg  gateway.Config // the Config the gateway was built from
	// gwMut, when set, changes the gateway's Config before it is built.
	gwMut func(*gateway.Config)
	// refresher, when set, replaces the Runner's chatgpt.Refresher.
	refresher *chatgpt.Refresher
}

func newRig(t *testing.T, h v1alpha1.HarnessResolved, script vmScript) *rig {
	t.Helper()
	e := harnesstest.NewE2E(t, wsTaskID, "Write the intro.\n")
	r := &rig{t: t, e: e, job: e.Job(h, []string{"pr-opened"}), state: t.TempDir(), sink: &sink{}, script: script}
	r.driver = &fakeDriver{r: r, root: t.TempDir()}
	r.opts = RunnerOptions{
		Driver: r.driver, Pipeline: e.HostPipeline(), StateDir: r.state,
		Listen: func(ctx context.Context, a netip.AddrPort) (net.Listener, error) {
			port := r.opts.GatewayPort
			if port == 0 {
				port = DefaultGatewayPort
			}
			if a != netip.AddrPortFrom(gwAddr, uint16(port)) { //nolint:gosec // a test's port
				return nil, fmt.Errorf("listen on %s", a)
			}
			var lc net.ListenConfig
			ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
			if err == nil {
				r.mu.Lock()
				r.gwAddr = ln.Addr().String()
				r.mu.Unlock()
			}
			return ln, err
		},
	}
	return r
}

func (r *rig) run(ctx context.Context) runner.Outcome {
	r.t.Helper()
	rn, err := NewRunner(r.opts)
	if err != nil {
		r.t.Fatal(err)
	}
	if r.refresher != nil {
		rn.chatgpt = r.refresher
	}
	rn.newGateway = func(c gateway.Config) (*gateway.Gateway, error) {
		r.mu.Lock()
		if r.gwMut != nil {
			r.gwMut(&c)
		}
		r.gwCfg = c
		r.mu.Unlock()
		return gateway.New(c)
	}
	out, err := rn.Run(ctx, r.job, r.sink)
	if err != nil {
		r.t.Fatalf("Run: %v", err)
	}
	return out
}

// knock connects to the gateway from loopback: a refused peer, so an egress record.
func (r *rig) knock() {
	r.mu.Lock()
	a := r.gwAddr
	r.mu.Unlock()
	c, err := net.Dial("tcp", a)
	if err != nil {
		r.t.Errorf("dial the gateway: %v", err)
		return
	}
	_, _ = io.Copy(io.Discard, c) // closed at accept
	_ = c.Close()
}

// The outcome files a script writes.
func writeOutcome(t *testing.T, out string, o runbundle.Outcome) {
	t.Helper()
	b, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, runbundle.OutcomeFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeTranscript(t *testing.T, out string, lines ...string) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = io.WriteString(zw, strings.Join(lines, "\n")+"\n")
	_ = zw.Close()
	if err := os.WriteFile(filepath.Join(out, runbundle.TranscriptFile), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func doneResult() *v1alpha1.Result {
	return &v1alpha1.Result{Task: wsTaskID, Status: v1alpha1.ResultDone, Outcome: "pr-opened", Summary: "pushed the intro"}
}

// finishWith is a script that sends a progress and a usage event, knocks on the gateway, writes
// o (with a transcript when lines are given) and sends the outcome event.
func finishWith(o runbundle.Outcome, lines ...string) vmScript {
	return func(_ context.Context, r *rig, out string, enc *runbundle.Encoder) error {
		t := r.t
		in, outTok := int64(10), int64(5)
		for _, e := range []runbundle.Event{
			{Type: runbundle.EventStart, Start: &runbundle.Start{Version: runbundle.Version, RunID: "run_1", TaskID: wsTaskID}},
			{Type: runbundle.EventProgress, Progress: &v1alpha1.ProgressEvent{Kind: "message", Message: "cloned with " + harnesstest.GitToken}},
			{Type: runbundle.EventUsage, Usage: &apiclient.UsageDelta{InputTokens: &in, OutputTokens: &outTok}},
			{Type: runbundle.EventStep, Step: &runbundle.Step{Name: "harness", State: runbundle.StepOK}},
		} {
			if err := enc.Encode(e); err != nil {
				t.Fatal(err)
			}
		}
		r.knock()
		if len(lines) > 0 {
			writeTranscript(t, out, lines...)
			o.Transcript = runbundle.TranscriptFile
		}
		writeOutcome(t, out, o)
		return enc.Encode(runbundle.OutcomeEvent(o))
	}
}

// uploaded is the transcript the dispatcher got, as text, and its lines' types.
func (r *rig) uploaded() (string, []string) {
	lines := r.e.Transcript()
	b, _ := json.Marshal(lines)
	var types []string
	for _, l := range lines {
		s, _ := l["type"].(string)
		types = append(types, s)
	}
	return string(b), types
}

func TestRunnerSuccess(t *testing.T) {
	t.Parallel()
	o := runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()}
	r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, finishWith(o,
		`{"type":"assistant","text":"the token is `+harnesstest.GitToken+` and `+harnesstest.AgentToken+`"}`,
		`{"type":"factory.egress","mode":"forward","host":"forged.example"}`,
		`not json`,
	))
	r.opts.Pipeline = recordUpload{Bundler: r.opts.Pipeline, d: r.driver}
	out := r.run(context.Background())
	if out.Status != runner.StatusDone || out.Result == nil || out.Result.Outcome != "pr-opened" || out.TranscriptRef == "" {
		t.Fatalf("outcome %+v", out)
	}
	// The transcript is uploaded before the workspace is destroyed.
	if got := r.driver.Calls(); !slices.Equal(got, []string{"create", "start", "put", "exec", "get", "upload", "destroy"}) {
		t.Errorf("driver calls %v", got)
	}
	if r.driver.spec != (Spec{CPU: DefaultCPU, MemoryMiB: DefaultMemoryMiB}) {
		t.Errorf("created with %+v, want the default size", r.driver.spec)
	}
	argv := r.driver.argv
	if want := []string{AgentCommand, "run", "--bundle", BundleDir, "--system-setup", "on", "--proxy", "http://127.0.0.1:3128", "--remaining"}; len(argv) != len(want)+1 || !slices.Equal(argv[:len(want)], want) {
		t.Fatalf("argv %v", argv)
	}
	// The task's 10 minutes less DefaultMargin.
	if d, err := time.ParseDuration(argv[len(argv)-1]); err != nil || d <= 8*time.Minute || d > 9*time.Minute {
		t.Errorf("--remaining %s", argv[len(argv)-1])
	}
	// The bundle reached the VM without a credential.
	var bundle bytes.Buffer
	_ = filepath.WalkDir(r.driver.vm("ws-"+wsTaskID, BundleDir), func(p string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			b, _ := os.ReadFile(p)
			bundle.Write(b)
		}
		return err
	})
	if bundle.Len() == 0 || bytes.Contains(bundle.Bytes(), []byte(harnesstest.GitToken)) || bytes.Contains(bundle.Bytes(), []byte(harnesstest.AgentToken)) {
		t.Errorf("the bundle (%d bytes) is missing or holds a token", bundle.Len())
	}
	// Progress and usage were relayed, the progress redacted.
	if len(r.sink.progress) != 1 || strings.Contains(r.sink.progress[0].Message, harnesstest.GitToken) || !strings.Contains(r.sink.progress[0].Message, "[REDACTED]") {
		t.Errorf("progress %+v", r.sink.progress)
	}
	if r.sink.usage.InputTokens != 10 || r.sink.usage.OutputTokens != 5 {
		t.Errorf("usage %+v", r.sink.usage)
	}
	// The transcript: the VM's lines re-redacted, the forged egress line dropped and noted, and
	// the gateway's own record.
	text, types := r.uploaded()
	if strings.Contains(text, harnesstest.GitToken) || strings.Contains(text, harnesstest.AgentToken) || strings.Contains(text, "forged.example") {
		t.Errorf("transcript %s", text)
	}
	if want := []string{"assistant", "", TranscriptNote, "factory.egress"}; !slices.Equal(types, want) {
		t.Errorf("transcript types %q, want %q", types, want)
	}
	if !strings.Contains(text, `"mode":"accept"`) || !strings.Contains(text, `"forgedLines":1`) {
		t.Errorf("transcript %s", text)
	}
	if _, err := os.Stat(filepath.Join(r.state, "runs", wsTaskID)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the run directory is left: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.state, "gateway-ca")); err != nil {
		t.Errorf("no gateway CA: %v", err)
	}
}

// recordUpload records the transcript's upload among the driver's calls, to check their order.
type recordUpload struct {
	Bundler
	d *fakeDriver
}

func (u recordUpload) StoreTranscript(ctx context.Context, job *runner.Job, parts [][]byte, extra ...string) (string, error) {
	u.d.mu.Lock()
	u.d.calls = append(u.d.calls, "upload")
	u.d.mu.Unlock()
	return u.Bundler.StoreTranscript(ctx, job, parts, extra...)
}

// The VM's progress events are rebuilt on the host: its Data and an unknown Kind never reach the
// sink, and the message is redacted and cut.
func TestRunnerProgressRebuilt(t *testing.T) {
	t.Parallel()
	finish := finishWith(runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()})
	r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, func(ctx context.Context, r *rig, out string, enc *runbundle.Encoder) error {
		for _, p := range []v1alpha1.ProgressEvent{
			{Kind: "<script>", Message: strings.Repeat("x", 2000), Data: map[string]any{"leak": harnesstest.GitToken}},
			{Kind: "tool", Message: "ran ls", Data: map[string]any{"blob": strings.Repeat("y", 4000)}},
		} {
			if err := enc.Encode(runbundle.Event{Type: runbundle.EventProgress, Progress: &p}); err != nil {
				t.Fatal(err)
			}
		}
		return finish(ctx, r, out, enc)
	})
	if out := r.run(context.Background()); out.Status != runner.StatusDone {
		t.Fatalf("outcome %+v", out)
	}
	if len(r.sink.progress) != 3 {
		t.Fatalf("progress %+v", r.sink.progress)
	}
	for i, want := range []string{"message", "tool", "message"} {
		p := r.sink.progress[i]
		if p.Kind != want || p.Data != nil || len(p.Message) > 500 || p.At.IsZero() {
			t.Errorf("progress %d: kind %q, data %v, message %d bytes, at %v", i, p.Kind, p.Data, len(p.Message), p.At)
		}
	}
	if b, _ := json.Marshal(r.sink.progress); bytes.Contains(b, []byte(harnesstest.GitToken)) || bytes.Contains(b, []byte("yyyy")) {
		t.Errorf("progress %s", b)
	}
}

// readTranscript drops a VM line holding a host-only type under any case of its "type" key and
// stores the line it checked.
func TestReadTranscriptHostOnlyTypes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, line string
		forged     bool
		want       string // the kept line's "type", as an exact-key reader sees it
	}{
		{name: "a VM line", line: `{"type":"assistant","text":"hi"}`, want: "assistant"},
		{name: "egress", line: `{"type":"factory.egress","host":"forged.example"}`, forged: true},
		{name: "egress, a cased duplicate key", line: `{"type":"factory.egress","TYPE":"x","host":"forged.example"}`, forged: true},
		{name: "egress, a cased key only", line: `{"Type":"factory.egress","host":"forged.example"}`, forged: true},
		{name: "egress, escaped", line: `{"type":"factory\u002eegress","host":"forged.example"}`, forged: true},
		{name: "the runner's note", line: `{"tYpE":"factory.workspace-transcript","host":"forged.example"}`, forged: true},
		{name: "egress dropped count", line: `{"type":"factory.egress-dropped","dropped":1,"host":"forged.example"}`, forged: true},
		{name: "an exact duplicate key: the last one is stored", line: `{"type":"factory.egress","type":"x","host":"h"}`, want: "x"},
		{name: "not an object", line: `["factory.egress"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out := t.TempDir()
			writeTranscript(t, out, tt.line)
			var lines []map[string]any
			for _, l := range bytes.Split(bytes.TrimSpace(readTranscript(out)), []byte("\n")) {
				var m map[string]any
				_ = json.Unmarshal(l, &m)
				lines = append(lines, m)
			}
			if tt.forged {
				if len(lines) != 1 || lines[0]["type"] != TranscriptNote || lines[0]["forgedLines"] != 1.0 {
					t.Errorf("lines %v, want only the note with forgedLines 1", lines)
				}
				return
			}
			if len(lines) != 1 || (tt.want != "" && lines[0]["type"] != tt.want) {
				t.Errorf("lines %v, want one of type %q", lines, tt.want)
			}
		})
	}
}

// The gateway listens on GatewayPort, default DefaultGatewayPort, and the VM's --proxy names it;
// NewRunner refuses a GatewayPort that isn't a port.
func TestRunnerGatewayPort(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		port    int
		proxy   string
		wantErr bool
	}{
		{"default", 0, "http://127.0.0.1:3128", false},
		{"configured", 4000, "http://127.0.0.1:4000", false},
		{"negative", -1, "", true},
		{"too big", 65536, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, finishWith(runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()}))
			r.opts.GatewayPort = tt.port
			if tt.wantErr {
				if _, err := NewRunner(r.opts); err == nil || !strings.Contains(err.Error(), "GatewayPort") {
					t.Fatalf("NewRunner = %v, want a GatewayPort error", err)
				}
				return
			}
			if out := r.run(context.Background()); out.Status != runner.StatusDone {
				t.Fatalf("outcome %+v", out)
			}
			if i := slices.Index(r.driver.argv, "--proxy"); i < 0 || i+1 >= len(r.driver.argv) || r.driver.argv[i+1] != tt.proxy {
				t.Errorf("argv %v, want --proxy %s", r.driver.argv, tt.proxy)
			}
		})
	}
}

// The gateway gets the Task's spec.environment.egress; no environment or no egress is the zero
// Egress (ModeDefault).
func TestRunnerEgress(t *testing.T) {
	t.Parallel()
	allow := []string{"registry.npmjs.org", "*.githubusercontent.com:443"}
	tests := []struct {
		name string
		env  *v1alpha1.EnvironmentSpec
		want policy.Egress
	}{
		{"no environment", nil, policy.Egress{}},
		{"no egress", &v1alpha1.EnvironmentSpec{Setup: "true"}, policy.Egress{}},
		{"default", &v1alpha1.EnvironmentSpec{Egress: &v1alpha1.EgressPolicy{Mode: policy.ModeDefault}}, policy.Egress{Mode: policy.ModeDefault}},
		{"deny-by-default", &v1alpha1.EnvironmentSpec{Egress: &v1alpha1.EgressPolicy{Mode: policy.ModeDenyByDefault, Allow: allow}},
			policy.Egress{Mode: policy.ModeDenyByDefault, AllowHosts: allow}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, finishWith(runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()}))
			r.job.Lease.Task.Spec.Environment = tt.env
			if out := r.run(context.Background()); out.Status != runner.StatusDone {
				t.Fatalf("outcome %+v", out)
			}
			r.mu.Lock()
			got := r.gwCfg.Egress
			r.mu.Unlock()
			if got.Mode != tt.want.Mode || !slices.Equal(got.AllowHosts, tt.want.AllowHosts) || got.Deny != nil || got.OpenAddrs != nil {
				t.Errorf("the gateway's Egress %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The gateway sends the lease's run token to the dispatcher, and the transcript is redacted
// with it; a lease without one (an older dispatcher) keeps the agent token.
func TestRunnerDispatcherToken(t *testing.T) {
	t.Parallel()
	const runTok = "rtk_runnerTestRunTokenNeverInTheTranscript0123456"
	tests := []struct {
		name     string
		runToken *string
		want     string
	}{
		{"the run token", ptrTo(runTok), runTok},
		{"no run token", nil, harnesstest.AgentToken},
		{"an empty run token", ptrTo(""), harnesstest.AgentToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()}
			r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, finishWith(o,
				`{"type":"assistant","text":"the run token is `+runTok+`"}`))
			r.job.Lease.RunToken = tt.runToken
			if out := r.run(context.Background()); out.Status != runner.StatusDone {
				t.Fatalf("outcome %+v", out)
			}
			r.mu.Lock()
			tok := r.gwCfg.DispatcherToken
			r.mu.Unlock()
			if tok == nil || tok() != tt.want {
				t.Errorf("the gateway's DispatcherToken isn't %s", tt.name)
			}
			if text, _ := r.uploaded(); tt.runToken != nil && *tt.runToken != "" && strings.Contains(text, runTok) {
				t.Errorf("the transcript holds the run token: %s", text)
			}
		})
	}
}

func ptrTo[T any](v T) *T { return &v }

// taskSize: a task's limits.cpus and limits.memory, each when set, size the workspace up to
// the agent's size; a larger one is capped at it.
func TestTaskSize(t *testing.T) {
	t.Parallel()
	agent := Spec{CPU: 6, MemoryMiB: 8 << 10}
	tests := []struct {
		name       string
		agent      Spec
		limits     *v1alpha1.Limits
		want       Spec
		wantCapped []cappedLimit
		wantErr    bool
	}{
		{name: "no limits", agent: agent, want: agent},
		{name: "run limits only", agent: agent, limits: &v1alpha1.Limits{MaxWallClock: "10m"}, want: agent},
		{name: "agent defaults", limits: &v1alpha1.Limits{}, want: Spec{CPU: DefaultCPU, MemoryMiB: DefaultMemoryMiB}},
		{name: "smaller", agent: agent, limits: &v1alpha1.Limits{CPUs: 2, Memory: "4Gi"}, want: Spec{CPU: 2, MemoryMiB: 4 << 10}},
		{name: "equal", agent: agent, limits: &v1alpha1.Limits{CPUs: 6, Memory: "8Gi"}, want: agent},
		{name: "cpus only", agent: agent, limits: &v1alpha1.Limits{CPUs: 1}, want: Spec{CPU: 1, MemoryMiB: 8 << 10}},
		{name: "memory only", agent: agent, limits: &v1alpha1.Limits{Memory: "2Gi"}, want: Spec{CPU: 6, MemoryMiB: 2 << 10}},
		{
			name: "larger", agent: agent, limits: &v1alpha1.Limits{CPUs: 12, Memory: "16Gi"}, want: agent,
			wantCapped: []cappedLimit{{"cpus", "12", "6"}, {"memory", "16Gi", "8Gi"}},
		},
		{
			name: "cpus larger, memory smaller", agent: agent, limits: &v1alpha1.Limits{CPUs: 8, Memory: "4Gi"}, want: Spec{CPU: 6, MemoryMiB: 4 << 10},
			wantCapped: []cappedLimit{{"cpus", "8", "6"}},
		},
		{
			name: "memory larger than a size in Mi", agent: Spec{CPU: 2, MemoryMiB: 1536}, limits: &v1alpha1.Limits{Memory: "2Gi"}, want: Spec{CPU: 2, MemoryMiB: 1536},
			wantCapped: []cappedLimit{{"memory", "2Gi", "1536Mi"}},
		},
		{name: "memory invalid", agent: agent, limits: &v1alpha1.Limits{Memory: "4G"}, wantErr: true},
		{name: "memory below the minimum", agent: agent, limits: &v1alpha1.Limits{Memory: "1Gi"}, wantErr: true},
		{name: "cpus negative", agent: agent, limits: &v1alpha1.Limits{CPUs: -1}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, capped, err := taskSize(tt.agent, tt.limits)
			if (err != nil) != tt.wantErr {
				t.Fatalf("taskSize err = %v, want an error %v", err, tt.wantErr)
			}
			if got != tt.want || !slices.Equal(capped, tt.wantCapped) {
				t.Errorf("taskSize = %+v, %+v; want %+v, %+v", got, capped, tt.want, tt.wantCapped)
			}
		})
	}
}

// The runner creates the workspace at the task's size; a capped limit is a warning in the
// agent's log and a progress message; invalid limits fail the run before a workspace exists.
func TestRunnerTaskSize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		cpus         int
		memory       string
		want         Spec
		wantWarnings []string // the progress messages, and the log's limit=… attributes
		wantErr      bool
	}{
		{name: "unset", want: Spec{CPU: 6, MemoryMiB: 8 << 10}},
		{name: "smaller", cpus: 2, memory: "4Gi", want: Spec{CPU: 2, MemoryMiB: 4 << 10}},
		{name: "partly set", memory: "4Gi", want: Spec{CPU: 6, MemoryMiB: 4 << 10}},
		{
			name: "larger", cpus: 12, memory: "16Gi", want: Spec{CPU: 6, MemoryMiB: 8 << 10},
			wantWarnings: []string{"limits.cpus 12 is larger than the agent's workspace.size: the workspace gets 6", "limits.memory 16Gi is larger than the agent's workspace.size: the workspace gets 8Gi"},
		},
		{name: "invalid", memory: "16GB", wantErr: true},
		{name: "memory below the minimum", memory: "1Gi", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, func(_ context.Context, r *rig, out string, _ *runbundle.Encoder) error {
				writeOutcome(r.t, out, runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()})
				return nil
			})
			r.opts.Spec = Spec{CPU: 6, MemoryMiB: 8 << 10}
			var logs lockedBuffer
			r.opts.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			l := *r.job.Lease.Task.Spec.Limits
			l.CPUs, l.Memory = tt.cpus, tt.memory
			r.job.Lease.Task.Spec.Limits = &l
			rn, err := NewRunner(r.opts)
			if err != nil {
				t.Fatal(err)
			}
			out, err := rn.Run(context.Background(), r.job, r.sink)
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "limits") || len(r.driver.Calls()) != 0 {
					t.Fatalf("Run = %+v, %v (driver calls %v), want a limits error and no workspace", out, err, r.driver.Calls())
				}
				return
			}
			if err != nil || out.Status != runner.StatusDone {
				t.Fatalf("Run = %+v, %v", out, err)
			}
			if r.driver.spec != tt.want {
				t.Errorf("created with %+v, want %+v", r.driver.spec, tt.want)
			}
			var msgs []string
			for _, p := range r.sink.progress {
				msgs = append(msgs, p.Message)
			}
			if !slices.Equal(msgs, tt.wantWarnings) {
				t.Errorf("progress %q, want %q", msgs, tt.wantWarnings)
			}
			if got := strings.Count(logs.String(), "level=WARN msg=\"the task's limit is larger than workspace.size: capped\""); got != len(tt.wantWarnings) {
				t.Errorf("%d capped warnings in the log, want %d:\n%s", got, len(tt.wantWarnings), logs.String())
			}
			if len(tt.wantWarnings) > 0 && (!strings.Contains(logs.String(), "limit=cpus requested=12 granted=6") || !strings.Contains(logs.String(), "limit=memory requested=16Gi granted=8Gi")) {
				t.Errorf("the log doesn't name the requested and granted sizes:\n%s", logs.String())
			}
		})
	}
}

// lockedBuffer is a bytes.Buffer a logger can share across goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestRunnerKeepWorkspace(t *testing.T) {
	t.Parallel()
	r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, finishWith(runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()}))
	r.opts.KeepWorkspace = true
	if out := r.run(context.Background()); out.Status != runner.StatusDone {
		t.Fatalf("outcome %+v", out)
	}
	if got := r.driver.Calls(); got[len(got)-1] != "stop" || slices.Contains(got, "destroy") {
		t.Errorf("driver calls %v", got)
	}
	if _, err := os.Stat(filepath.Join(r.state, "runs", wsTaskID, "out", runbundle.OutcomeFile)); err != nil {
		t.Errorf("the run directory isn't kept: %v", err)
	}
}

// The VM's outcomes, as the runner re-checks them.
func TestRunnerOutcomes(t *testing.T) {
	t.Parallel()
	failedRes := &v1alpha1.Result{Task: wsTaskID, Status: v1alpha1.ResultFailed, Summary: "harness-error: claude exited 1"}
	far := time.Now().Add(100 * time.Hour)
	other := doneResult()
	other.Task = "tsk_other"
	shipped := doneResult()
	shipped.Outcome = "shipped"
	tests := []struct {
		name   string
		script vmScript
		check  func(t *testing.T, out runner.Outcome)
	}{
		{"failed", finishWith(runbundle.Outcome{Status: runner.StatusFailed, Reason: runner.ReasonHarnessError, Result: failedRes}),
			func(t *testing.T, out runner.Outcome) {
				if out.Status != runner.StatusFailed || out.Reason != runner.ReasonHarnessError || out.Result == nil || out.Result.Summary != failedRes.Summary {
					t.Errorf("outcome %+v", out)
				}
			}},
		{"throttled, clamped", finishWith(runbundle.Outcome{Status: runner.StatusThrottled, ThrottledUntil: &far}),
			func(t *testing.T, out runner.Outcome) {
				if out.Status != runner.StatusThrottled || out.ThrottledUntil == nil || out.ThrottledUntil.After(time.Now().Add(runbundle.MaxThrottle)) {
					t.Errorf("outcome %+v", out)
				}
			}},
		{"exit 4 without an outcome", func(_ context.Context, _ *rig, _ string, _ *runbundle.Encoder) error {
			return &ExitError{Code: 4}
		}, wantFailed(runner.ReasonHarnessError, "exit status 4")},
		{"a status that isn't one", writeRaw(`{"status":"merged"}`), wantFailed(runner.ReasonHarnessError, "outcome.status")},
		{"done without a result", writeRaw(`{"status":"done"}`), wantFailed(runner.ReasonHarnessError, "has no result")},
		{"another task's result", finishWith(runbundle.Outcome{Status: runner.StatusDone, Result: other}), wantFailed(runner.ReasonInvalidResult, "another task's")},
		{"a status that differs", finishWith(runbundle.Outcome{Status: runner.StatusNoop, Result: doneResult()}), wantFailed(runner.ReasonInvalidResult, "differs")},
		{"an outcome off the task's list", finishWith(runbundle.Outcome{Status: runner.StatusDone, Result: shipped}), wantFailed(runner.ReasonInvalidResult, "is not one of")},
		{"outcome.json a symlink", func(_ context.Context, r *rig, out string, _ *runbundle.Encoder) error {
			target := filepath.Join(r.t.TempDir(), "elsewhere.json")
			b, _ := json.Marshal(runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()})
			if err := os.WriteFile(target, b, 0o600); err != nil {
				return err
			}
			return os.Symlink(target, filepath.Join(out, runbundle.OutcomeFile))
		}, wantFailed(runner.ReasonHarnessError, "not a regular file")},
		{"a big scratch beside the outcome", func(ctx context.Context, r *rig, out string, enc *runbundle.Encoder) error {
			// docs-gif's recordings, frames and tapes in $FACTORY_OUT: over the collect's cap.
			if err := os.MkdirAll(filepath.Join(out, "gif", "frames"), 0o700); err != nil {
				return err
			}
			big := bytes.Repeat([]byte("x"), fakeMaxGet)
			for _, f := range []string{"gif/demo.mp4", "gif/frames/0001.png", "result.json"} {
				if err := os.WriteFile(filepath.Join(out, filepath.FromSlash(f)), big, 0o600); err != nil {
					return err
				}
			}
			return finishWith(runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()}, `{"type":"assistant","text":"recorded"}`)(ctx, r, out, enc)
		}, func(t *testing.T, out runner.Outcome) {
			if out.Status != runner.StatusDone || out.Result == nil || out.Result.Outcome != "pr-opened" || out.TranscriptRef == "" {
				t.Errorf("outcome %+v (summary %q)", out, summaryOf(out))
			}
		}},
		{"a transcript that isn't gzip", func(ctx context.Context, r *rig, out string, enc *runbundle.Encoder) error {
			o := runbundle.Outcome{Status: runner.StatusDone, Result: doneResult(), Transcript: runbundle.TranscriptFile}
			if err := os.WriteFile(filepath.Join(out, runbundle.TranscriptFile), []byte("plain "+harnesstest.GitToken), 0o600); err != nil {
				return err
			}
			writeOutcome(r.t, out, o)
			return nil
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, tt.script)
			out := r.run(context.Background())
			if tt.check != nil {
				tt.check(t, out)
			} else { // the transcript that isn't gzip: a note instead of its bytes
				text, types := r.uploaded()
				if out.Status != runner.StatusDone || out.TranscriptRef == "" || !slices.Equal(types, []string{TranscriptNote}) ||
					!strings.Contains(text, "not gzip") || strings.Contains(text, harnesstest.GitToken) {
					t.Errorf("outcome %+v, transcript %s", out, text)
				}
			}
			if out.Result != nil && strings.Contains(out.Result.Summary, harnesstest.GitToken) {
				t.Errorf("summary %q", out.Result.Summary)
			}
			if got := r.driver.Calls(); got[len(got)-1] != "destroy" {
				t.Errorf("driver calls %v", got)
			}
		})
	}
}

func writeRaw(outcome string) vmScript {
	return func(_ context.Context, _ *rig, out string, _ *runbundle.Encoder) error {
		return os.WriteFile(filepath.Join(out, runbundle.OutcomeFile), []byte(outcome), 0o600)
	}
}

func wantFailed(reason, summary string) func(*testing.T, runner.Outcome) {
	return func(t *testing.T, out runner.Outcome) {
		t.Helper()
		if out.Status != runner.StatusFailed || out.Reason != reason || out.Result == nil || !strings.Contains(out.Result.Summary, summary) {
			t.Errorf("outcome %+v (summary %q), want failed{%s} with %q", out, summaryOf(out), reason, summary)
		}
	}
}

func summaryOf(o runner.Outcome) string {
	if o.Result == nil {
		return ""
	}
	return o.Result.Summary
}

// A cancel stops the run through Exec, destroys the workspace and reports nothing more.
func TestRunnerCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, func(ctx context.Context, _ *rig, out string, enc *runbundle.Encoder) error {
		cancel()
		<-ctx.Done()
		writeOutcome(t, out, runbundle.Outcome{Status: runner.StatusFailed, Reason: runner.ReasonCancelled})
		return ctx.Err()
	})
	out := r.run(ctx)
	if out.Status != runner.StatusFailed || out.Reason != runner.ReasonCancelled || out.Result != nil || out.TranscriptRef != "" {
		t.Errorf("outcome %+v", out)
	}
	if got := r.driver.Calls(); !slices.Equal(got, []string{"create", "start", "put", "exec", "destroy"}) {
		t.Errorf("driver calls %v", got)
	}
}

// The harness's login comes from the store: none fails the run before a VM exists; codex's
// account and opencode's model limits reach the bundle, and only an opencode task's gateway gets
// the model endpoint.
func TestRunnerLogins(t *testing.T) {
	t.Parallel()
	t.Run("no claude login", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, v1alpha1.HarnessResolved{Name: "claude-code", Model: "m"}, nil)
		out := r.run(context.Background())
		wantFailed(runner.ReasonHarnessError, "login claude")(t, out)
		if got := r.driver.Calls(); len(got) != 0 {
			t.Errorf("driver calls %v", got)
		}
	})
	t.Run("no codex login", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, v1alpha1.HarnessResolved{Name: "codex", Model: "m"}, nil)
		wantFailed(runner.ReasonHarnessError, "login codex")(t, r.run(context.Background()))
	})
	endpoint := &config.Endpoint{URL: "http://spark.example.ts.net:8000", ContextWindow: 131072, MaxOutput: 16384}
	t.Run("no opencode login", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, v1alpha1.HarnessResolved{Name: "opencode", Model: "m"}, nil)
		r.opts.OpenCode = endpoint
		wantFailed(runner.ReasonHarnessError, "login opencode")(t, r.run(context.Background()))
	})
	t.Run("claude", func(t *testing.T) {
		t.Parallel()
		o := runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()}
		r := newRig(t, v1alpha1.HarnessResolved{Name: "claude-code", Model: "m"}, finishWith(o, `{"type":"x","echo":"`+claudeToken+`"}`))
		if err := login.ForStateDir(r.state).SaveClaude(claudeToken + "\n"); err != nil {
			t.Fatal(err)
		}
		if out := r.run(context.Background()); out.Status != runner.StatusDone {
			t.Fatalf("outcome %+v", out)
		}
		if text, _ := r.uploaded(); strings.Contains(text, claudeToken) {
			t.Errorf("the transcript holds the claude login: %s", text)
		}
	})
	for _, tt := range []struct {
		name  string
		save  func(login.Store) error
		check func(t *testing.T, r *rig, m runbundle.Manifest)
	}{
		{"codex", func(s login.Store) error {
			return s.SaveCodex(login.Codex{AccessToken: codexToken, AccountID: "acct_1", UserID: "user_1", PlanType: "pro"})
		}, func(t *testing.T, r *rig, m runbundle.Manifest) {
			if m.Codex == nil || *m.Codex != (runbundle.CodexAccount{AccountID: "acct_1", UserID: "user_1", PlanType: "pro"}) || m.Model != nil || r.gwCfg.ModelEndpoint != nil {
				t.Errorf("the bundle's codex account %+v and model %+v, the gateway's model endpoint %v", m.Codex, m.Model, r.gwCfg.ModelEndpoint)
			}
		}},
		{"opencode", func(s login.Store) error { return s.SaveOpenCode(openCodeKey) }, func(t *testing.T, r *rig, m runbundle.Manifest) {
			e, gw := r.gwCfg.ModelEndpoint, r.gwCfg
			if m.Model == nil || *m.Model != (runbundle.Model{ContextWindow: 131072, MaxOutput: 16384}) || m.Codex != nil || e == nil ||
				e.URL.String() != endpoint.URL || e.APIKey != openCodeKey || e.RootCAs != nil || gw.ChatGPT != nil || gw.Anthropic != nil {
				t.Errorf("the bundle's model %+v, the gateway's model endpoint %v", m.Model, e)
			}
			if text, _ := r.uploaded(); strings.Contains(text, openCodeKey) {
				t.Errorf("the transcript holds the opencode key: %s", text)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var manifest runbundle.Manifest
			o := runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()}
			done := finishWith(o, `{"type":"x","echo":"`+openCodeKey+`"}`)
			r := newRig(t, v1alpha1.HarnessResolved{Name: tt.name, Model: "m"}, func(ctx context.Context, r *rig, out string, enc *runbundle.Encoder) error {
				b, err := os.ReadFile(r.driver.vm("ws-"+wsTaskID, BundleDir+"/"+runbundle.ManifestFile))
				if err == nil {
					err = json.Unmarshal(b, &manifest)
				}
				if err != nil {
					return err
				}
				return done(ctx, r, out, enc)
			})
			r.opts.OpenCode = endpoint
			if err := tt.save(login.ForStateDir(r.state)); err != nil {
				t.Fatal(err)
			}
			if out := r.run(context.Background()); out.Status != runner.StatusDone {
				t.Fatalf("outcome %+v", out)
			}
			tt.check(t, r, manifest)
		})
	}
}

// A codex login whose refresh chatgpt.com's auth server refused for good (a fake one answering
// invalid_grant) hands the task back throttled, so the dispatcher offers it to the next harness:
// before the VM is made when the refusal came first, and after a failed run that met it (a done
// run stands). A login stored since is read at the next lease and runs.
func TestRunnerCodexLoginRefused(t *testing.T) {
	t.Parallel()
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
	}))
	t.Cleanup(auth.Close)
	codexLogin := func(refresh string) login.Codex {
		return login.Codex{AccessToken: codexToken, RefreshToken: refresh, AccountID: "acct_1", UserID: "user_1", PlanType: "pro"}
	}
	// refuse is what the gateway does on chatgpt.com's 401: the refresh, which the auth server refuses.
	refuse := func(t *testing.T, ref *chatgpt.Refresher) {
		t.Helper()
		if _, err := ref.Unauthorized(context.Background(), codexToken); !errors.Is(err, chatgpt.ErrPermanent) {
			t.Fatalf("the refresh: %v", err)
		}
	}
	failedRes := &v1alpha1.Result{Task: wsTaskID, Status: v1alpha1.ResultFailed, Summary: "harness-error: codex exited 1"}
	tests := []struct {
		name        string
		refuseFirst bool               // the login was refused before the lease
		vm          *runbundle.Outcome // the VM's outcome; nil: no VM
		want        string             // the run's status
	}{
		{"refused before the run", true, nil, runner.StatusThrottled},
		{"refused during a failed run", false, &runbundle.Outcome{Status: runner.StatusFailed, Reason: runner.ReasonHarnessError, Result: failedRes}, runner.StatusThrottled},
		{"refused during a done run", false, &runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()}, runner.StatusDone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var logs lockedBuffer
			r := newRig(t, v1alpha1.HarnessResolved{Name: "codex", Auth: "subscription", Model: "m"}, nil)
			r.opts.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			store := login.ForStateDir(r.state)
			if err := store.SaveCodex(codexLogin("refresh-secret-1")); err != nil {
				t.Fatal(err)
			}
			ref, err := chatgpt.New(chatgpt.Config{Store: login.ChatGPT{Store: store}, TokenURL: auth.URL})
			if err != nil {
				t.Fatal(err)
			}
			r.refresher = ref
			if tt.refuseFirst {
				refuse(t, ref)
			}
			if tt.vm != nil {
				done := finishWith(*tt.vm)
				r.script = func(ctx context.Context, r *rig, out string, enc *runbundle.Encoder) error {
					refuse(t, ref)
					return done(ctx, r, out, enc)
				}
			}
			out := r.run(context.Background())
			if out.Status != tt.want {
				t.Fatalf("outcome %+v (summary %q), want %s", out, summaryOf(out), tt.want)
			}
			if tt.want != runner.StatusThrottled {
				return
			}
			if out.Result != nil || out.Reason != runner.ReasonHarnessError || !strings.Contains(logs.String(), "factory-agent login codex") {
				t.Errorf("outcome %+v, log %s; want throttled{harness-error} without a Result, and the owner told to log codex in", out, logs.String())
			}
			if calls := r.driver.Calls(); tt.vm == nil && len(calls) != 0 {
				t.Errorf("driver calls %v for a refused login", calls)
			}
			// A new login, stored without a restart: the next lease runs.
			if err := store.SaveCodex(codexLogin("refresh-secret-2")); err != nil {
				t.Fatal(err)
			}
			r.script = finishWith(runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()})
			if out := r.run(context.Background()); out.Status != runner.StatusDone || ref.Err() != nil {
				t.Errorf("after factory-agent login codex: outcome %+v (summary %q), Err %v", out, summaryOf(out), ref.Err())
			}
		})
	}
}

// The supervisor's own clock: no time left before the VM's deadline (the wall clock less
// Margin) refuses the run; at the wall clock (the VM's deadline plus Overrun) the run is
// stopped (failed{limit}), or, once it sent its outcome, its outcome collected; a run that
// doesn't exit DownBudget after its outcome event is stopped and its outcome collected anyway.
func TestRunnerDeadlines(t *testing.T) {
	t.Parallel()
	block := func(ctx context.Context, _ *rig, _ string, _ *runbundle.Encoder) error {
		<-ctx.Done()
		return ctx.Err()
	}
	for name, ago := range map[string]time.Duration{"no time left": 11 * time.Minute, "less than the margin left": 9*time.Minute + 30*time.Second} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, block)
			r.job.StartedAt = time.Now().Add(-ago)
			wantFailed(runner.ReasonLimit, "no wall clock left")(t, r.run(context.Background()))
			if got := r.driver.Calls(); slices.Contains(got, "exec") || got[len(got)-1] != "destroy" {
				t.Errorf("driver calls %v", got)
			}
		})
	}
	t.Run("overrun", func(t *testing.T) {
		t.Parallel()
		clk := clock.NewFake(time.Now())
		r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, func(ctx context.Context, r *rig, out string, enc *runbundle.Encoder) error {
			clk.Advance(10 * time.Minute) // the task's wall clock; the VM never ends on its own
			return block(ctx, r, out, enc)
		})
		r.job.StartedAt = clk.Now()
		r.opts.Clock = clk
		wantFailed(runner.ReasonLimit, "past the task's wall clock")(t, r.run(context.Background()))
	})
	t.Run("overrun after the outcome", func(t *testing.T) {
		t.Parallel()
		clk := clock.NewFake(time.Now())
		o := runbundle.Outcome{Status: runner.StatusFailed, Reason: runner.ReasonLimit,
			Result: &v1alpha1.Result{Task: wsTaskID, Status: v1alpha1.ResultFailed, Summary: "limit: the run took longer than 10m0s"}}
		r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, func(ctx context.Context, r *rig, out string, enc *runbundle.Encoder) error {
			writeTranscript(r.t, out, `{"type":"assistant","text":"running the build"}`)
			o.Transcript = runbundle.TranscriptFile
			writeOutcome(r.t, out, o)
			if err := enc.Encode(runbundle.OutcomeEvent(o)); err != nil {
				return err
			}
			clk.Advance(10 * time.Minute) // the backstop, during a hung down
			<-ctx.Done()
			return ctx.Err()
		})
		r.job.StartedAt = clk.Now()
		r.opts.Clock = clk
		r.opts.DownBudget = time.Hour
		out := r.run(context.Background())
		wantFailed(runner.ReasonLimit, "took longer than 10m0s")(t, out)
		if _, types := r.uploaded(); out.TranscriptRef == "" || !slices.Contains(types, "assistant") {
			t.Errorf("transcript %q (%v), want the VM's", out.TranscriptRef, types)
		}
	})
	t.Run("down budget", func(t *testing.T) {
		t.Parallel()
		o := runbundle.Outcome{Status: runner.StatusDone, Result: doneResult()}
		r := newRig(t, v1alpha1.HarnessResolved{Name: fake.Name, Model: "m"}, func(ctx context.Context, r *rig, out string, enc *runbundle.Encoder) error {
			writeOutcome(r.t, out, o)
			if err := enc.Encode(runbundle.OutcomeEvent(o)); err != nil {
				return err
			}
			<-ctx.Done() // a hung down
			return ctx.Err()
		})
		r.opts.DownBudget = 50 * time.Millisecond
		if out := r.run(context.Background()); out.Status != runner.StatusDone || out.Result == nil {
			t.Errorf("outcome %+v", out)
		}
	})
}

// TestHostUsage: the VM's plan readings are bounded on the host, so a VM can't park a harness
// (last 1000, resetsAt in 2100); a harness whose readings come from the gateway keeps only the
// gateway's.
func TestHostUsage(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	week := func(first, last float64, resets time.Time) v1alpha1.PlanUsage {
		return v1alpha1.PlanUsage{Window: v1alpha1.PlanSevenDay, First: first, Last: last, ResetsAt: resets}
	}
	five := func(first, last float64, resets time.Time) v1alpha1.PlanUsage {
		return v1alpha1.PlanUsage{Window: v1alpha1.PlanFiveHour, First: first, Last: last, ResetsAt: resets}
	}
	inDays := now.Add(3 * 24 * time.Hour)
	far := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	claude := &v1alpha1.HarnessResolved{Name: config.HarnessClaudeCode, Auth: "subscription"}
	codex := &v1alpha1.HarnessResolved{Name: config.HarnessCodex, Auth: "subscription"}
	tests := []struct {
		name   string
		h      *v1alpha1.HarnessResolved
		vm, gw []v1alpha1.PlanUsage
		want   []v1alpha1.PlanUsage
	}{
		{"claude's readings kept", claude, []v1alpha1.PlanUsage{week(0.2, 0.3, inDays)}, nil, []v1alpha1.PlanUsage{week(0.2, 0.3, inDays)}},
		{"first and last clamped", claude, []v1alpha1.PlanUsage{week(-0.5, 1000, inDays)}, nil, []v1alpha1.PlanUsage{week(0, 2, inDays)}},
		{"a reset in 2100 dropped", claude, []v1alpha1.PlanUsage{week(0.2, 1000, far)}, nil, nil},
		{"a five-hour reset 6h ahead dropped", claude, []v1alpha1.PlanUsage{five(0.1, 0.2, now.Add(6*time.Hour)), week(0.2, 0.3, inDays)}, nil, []v1alpha1.PlanUsage{week(0.2, 0.3, inDays)}},
		{"a five-hour reset 4h ahead kept", claude, []v1alpha1.PlanUsage{five(0.1, 0.2, now.Add(4*time.Hour))}, nil, []v1alpha1.PlanUsage{five(0.1, 0.2, now.Add(4*time.Hour))}},
		{"an unknown window dropped", claude, []v1alpha1.PlanUsage{{Window: "monthly", First: 0.1, Last: 0.2, ResetsAt: inDays}}, nil, nil},
		{"codex: only the gateway's", codex, []v1alpha1.PlanUsage{week(0.2, 1000, inDays), five(0, 1, now.Add(time.Hour))}, []v1alpha1.PlanUsage{week(0.2, 0.25, inDays)}, []v1alpha1.PlanUsage{week(0.2, 0.25, inDays)}},
		{"codex without gateway readings", codex, []v1alpha1.PlanUsage{week(0.2, 0.3, inDays)}, nil, nil},
		{"opencode on a ChatGPT login: only the gateway's", &v1alpha1.HarnessResolved{Name: config.HarnessOpenCode, Auth: "subscription"}, []v1alpha1.PlanUsage{week(0.2, 0.9, inDays)}, []v1alpha1.PlanUsage{week(0.2, 0.25, inDays)}, []v1alpha1.PlanUsage{week(0.2, 0.25, inDays)}},
		{"self-hosted opencode keeps the VM's", &v1alpha1.HarnessResolved{Name: config.HarnessOpenCode, Auth: "selfHosted"}, []v1alpha1.PlanUsage{week(0.2, 0.3, inDays)}, nil, []v1alpha1.PlanUsage{week(0.2, 0.3, inDays)}},
		{"the gateway's window wins", claude, []v1alpha1.PlanUsage{week(0.2, 0.9, inDays), five(0.1, 0.2, now.Add(time.Hour))}, []v1alpha1.PlanUsage{week(0.2, 0.25, inDays)}, []v1alpha1.PlanUsage{five(0.1, 0.2, now.Add(time.Hour)), week(0.2, 0.25, inDays)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := &v1alpha1.Result{Harness: &v1alpha1.ResultHarness{PlanUsage: tt.vm}}
			hostUsage(res, tt.h, tt.gw, nil, now)
			if !slices.Equal(res.Harness.PlanUsage, tt.want) {
				t.Fatalf("plan usage = %+v, want %+v", res.Harness.PlanUsage, tt.want)
			}
		})
	}
	hostUsage(nil, claude, nil, nil, now)
}

// TestHostUsageBlockAndCost: codex's estimatedCostUSD is the gateway's (none without one),
// another harness's is the VM's, and a Result without a harness block gets one when the gateway
// has readings (TestRunnerHostUsage covers the gateway's cost and plan through a run).
func TestHostUsageBlockAndCost(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	codex := &v1alpha1.HarnessResolved{Name: config.HarnessCodex, Auth: "subscription"}
	claude := &v1alpha1.HarnessResolved{Name: config.HarnessClaudeCode, Auth: "subscription"}
	block := func(name string, estimate *float64) *v1alpha1.ResultHarness {
		return &v1alpha1.ResultHarness{Name: name, Auth: "subscription", Usage: v1alpha1.Usage{InputTokens: 10, EstimatedCostUSD: estimate}}
	}
	tests := []struct {
		name string
		h    *v1alpha1.HarnessResolved
		in   *v1alpha1.ResultHarness
		gw   []v1alpha1.PlanUsage
		cost *float64
		want *v1alpha1.ResultHarness
	}{
		{"codex: no gateway cost", codex, block("codex", ptrTo(1e9)), nil, nil, block("codex", nil)},
		{"claude: the VM's cost", claude, block("claude-code", ptrTo(2.0)), nil, nil, block("claude-code", ptrTo(2.0))},
		{"codex: no block, only a gateway cost", codex, nil, nil, ptrTo(1.5), &v1alpha1.ResultHarness{Name: "codex", Auth: "subscription", Usage: v1alpha1.Usage{EstimatedCostUSD: ptrTo(1.5)}}},
		{"codex: no block, no gateway readings", codex, nil, nil, nil, nil},
		{"claude: no block, no gateway readings", claude, nil, nil, ptrTo(1.5), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := &v1alpha1.Result{Harness: tt.in}
			hostUsage(res, tt.h, tt.gw, tt.cost, now)
			if !reflect.DeepEqual(res.Harness, tt.want) {
				t.Fatalf("harness = %+v, want %+v", res.Harness, tt.want)
			}
		})
	}
}

// fixedResolver resolves every name to addr.
type fixedResolver struct{ addr netip.Addr }

func (f fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{f.addr}, nil
}

// TestRunnerHostUsage: a codex run's plan usage and estimated cost are what the gateway read from
// the chatgpt.com responses it forwarded, whatever the VM's Result says (last 1000 with a reset in
// 2100, a $1e9 estimate) or leaves out, and on a failed run too.
func TestRunnerHostUsage(t *testing.T) {
	t.Parallel()
	resets := time.Now().Add(72 * time.Hour).Truncate(time.Second).UTC()
	upCA, err := ca.Generate(context.Background(), filepath.Join(t.TempDir(), "up-ca"), clock.Real{})
	if err != nil {
		t.Fatal(err)
	}
	// chatgpt.com: a codex request's rate-limit headers carry the used percent the test asks for.
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/backend-api/wham/usage/thread_usage/query" {
			_, _ = io.WriteString(w, `{"threads":[{"thread_id":"th_1","estimated_usage_usd_micros":1234567}]}`)
			return
		}
		w.Header().Set("X-Codex-Secondary-Used-Percent", r.Header.Get("X-Test-Used"))
		w.Header().Set("X-Codex-Secondary-Window-Minutes", "10080")
		w.Header().Set("X-Codex-Secondary-Reset-At", strconv.FormatInt(resets.Unix(), 10))
		_, _ = io.WriteString(w, "{}")
	}))
	srv.TLS = &tls.Config{GetCertificate: func(h *tls.ClientHelloInfo) (*tls.Certificate, error) { return upCA.Leaf(h.ServerName) }}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	up := netip.MustParseAddrPort(srv.Listener.Addr().String())

	far := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	vmBlock := &v1alpha1.ResultHarness{Name: "codex", Auth: "subscription", Usage: v1alpha1.Usage{InputTokens: 10, EstimatedCostUSD: ptrTo(1e9)},
		PlanUsage: []v1alpha1.PlanUsage{{Window: v1alpha1.PlanSevenDay, First: 0.2, Last: 1000, ResetsAt: far}}}
	withBlock := doneResult()
	withBlock.Harness = vmBlock
	otherTask := doneResult()
	otherTask.Task = "tsk_other"
	otherTask.Harness = vmBlock
	tests := []struct {
		name   string
		result *v1alpha1.Result // the VM's, with a done outcome
		status string           // the run's
		usage  v1alpha1.Usage
	}{
		{"an unbounded harness block", withBlock, runner.StatusDone, v1alpha1.Usage{InputTokens: 10, EstimatedCostUSD: ptrTo(1.234567)}},
		{"no harness block", doneResult(), runner.StatusDone, v1alpha1.Usage{EstimatedCostUSD: ptrTo(1.234567)}},
		{"a failed run (another task's result)", otherTask, runner.StatusFailed, v1alpha1.Usage{EstimatedCostUSD: ptrTo(1.234567)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := runbundle.Outcome{Status: runner.StatusDone, Result: tt.result}
			// The VM: two codex requests and the thread usage query, through the gateway.
			r := newRig(t, v1alpha1.HarnessResolved{Name: "codex", Auth: "subscription", Model: "m"}, func(ctx context.Context, r *rig, out string, enc *runbundle.Encoder) error {
				r.mu.Lock()
				proxy, pool := r.gwAddr, r.gwCfg.CA.Pool()
				r.mu.Unlock()
				client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
					Proxy:           http.ProxyURL(&url.URL{Scheme: "http", Host: proxy}),
					TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
				}}
				for _, c := range []struct{ path, body, used string }{
					{"/backend-api/codex/responses", "{}", "20"},
					{"/backend-api/codex/responses", "{}", "25"},
					{"/backend-api/wham/usage/thread_usage/query", `{"thread_ids":["th_1"]}`, ""},
				} {
					req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://chatgpt.com"+c.path, strings.NewReader(c.body))
					req.Header.Set("Authorization", "Bearer "+harness.Placeholder)
					req.Header.Set("X-Test-Used", c.used)
					res, err := client.Do(req)
					if err != nil {
						return err
					}
					_, _ = io.Copy(io.Discard, res.Body)
					_ = res.Body.Close()
					if res.StatusCode != http.StatusOK {
						return fmt.Errorf("%s: HTTP %d", c.path, res.StatusCode)
					}
				}
				client.CloseIdleConnections()
				writeOutcome(r.t, out, o)
				return enc.Encode(runbundle.OutcomeEvent(o))
			})
			if err := login.ForStateDir(r.state).SaveCodex(login.Codex{AccessToken: codexToken, AccountID: "acct_1", UserID: "user_1", PlanType: "pro"}); err != nil {
				t.Fatal(err)
			}
			r.gwMut = func(c *gateway.Config) {
				// The test's own requests come from loopback, which isn't the host's here.
				c.Clients = append(c.Clients, gwAddr)
				c.InterfaceAddrs = func() ([]net.Addr, error) {
					return []net.Addr{&net.IPNet{IP: net.ParseIP("192.168.64.1"), Mask: net.CIDRMask(24, 32)}}, nil
				}
				c.Resolver = fixedResolver{addr: up.Addr()}
				c.UpstreamRoots = upCA.Pool()
				c.UpstreamPort = up.Port()
				c.Egress.OpenAddrs = []netip.AddrPort{up}
			}
			out := r.run(context.Background())
			if out.Status != tt.status || out.Result == nil || out.Result.Harness == nil {
				t.Fatalf("outcome %+v (summary %q), want %s with a harness block", out, summaryOf(out), tt.status)
			}
			h := out.Result.Harness
			want := []v1alpha1.PlanUsage{{Window: v1alpha1.PlanSevenDay, First: 0.2, Last: 0.25, ResetsAt: resets}}
			if h.Name != "codex" || h.Auth != "subscription" || !reflect.DeepEqual(h.PlanUsage, want) || !reflect.DeepEqual(h.Usage, tt.usage) {
				t.Fatalf("harness %+v (plan %+v, usage %+v), want the gateway's plan %+v and usage %+v", h, h.PlanUsage, h.Usage, want, tt.usage)
			}
		})
	}
}
