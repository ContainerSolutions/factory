package workspace

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ContainerSolutions/factory/internal/agent/config"
	"github.com/ContainerSolutions/factory/internal/agent/gateway"
	"github.com/ContainerSolutions/factory/internal/agent/gateway/ca"
	"github.com/ContainerSolutions/factory/internal/agent/gateway/chatgpt"
	"github.com/ContainerSolutions/factory/internal/agent/gateway/policy"
	"github.com/ContainerSolutions/factory/internal/agent/harness"
	"github.com/ContainerSolutions/factory/internal/agent/login"
	"github.com/ContainerSolutions/factory/internal/agent/pipeline"
	"github.com/ContainerSolutions/factory/internal/agent/runbundle"
	"github.com/ContainerSolutions/factory/internal/agent/runner"
	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/clock"
)

// The workspace runner's fixed places (supervise.md, "The workspace runner").
const (
	// BundleDir is where Put lays the run bundle in the VM: on the root disk, since the
	// bundle's skills hold executables and /run is a noexec tmpfs. vmrun.DefaultBundle agrees.
	BundleDir = "/var/lib/factory/run"
	// VMOutDir is factory-agent run's out/ in the VM (--work /work).
	VMOutDir = "/work/out"
	// AgentCommand is factory-agent in the VM (the base image puts it on PATH).
	AgentCommand = "factory-agent"
)

// Defaults of RunnerOptions.
const (
	// DefaultGatewayPort is the gateway's port on the VM's gateway address when GatewayPort is
	// zero: workspace.gatewayPort's default, which the host's firewall opens.
	DefaultGatewayPort = config.DefaultGatewayPort
	// DefaultMargin is how long before the task's wall clock the VM's own deadline fires
	// (--remaining is what is left of the wall clock less the margin): the harness is stopped and
	// the outcome and the transcript are written before the wall clock, and the dispatcher's
	// grace past it (controllers.DefaultWallClockGrace, 2 minutes) is left to collect, upload
	// and complete while the lease holds.
	DefaultMargin = time.Minute
	// DefaultOverrun is how long past the VM's deadline the runner lets the VM run before it
	// cancels it: with DefaultMargin, at the task's wall clock.
	DefaultOverrun = time.Minute
	// DefaultDownBudget is how long the runner waits for factory-agent run to exit after its
	// outcome event (its environment's down, at most --down-timeout).
	DefaultDownBudget = pipeline.StackDownTimeout + 30*time.Second
	// releaseTimeout bounds Destroy or Stop, and uploadTimeout the transcript upload.
	releaseTimeout = 5 * time.Minute
	uploadTimeout  = 30 * time.Second
)

// The caps on what the runner reads from the VM, besides runbundle's.
const (
	maxTranscriptRaw  = 256 << 20 // the VM's transcript, decompressed
	maxTranscriptLine = 1 << 20   // one of its lines; a longer one is dropped
	maxEgressRecords  = 50_000
	maxStderr         = 64 << 10
)

// Bundler is what the runner needs of the host's run pipeline (*pipeline.Pipeline): the run
// bundle before the VM exists, and the transcript and environment log uploads after.
type Bundler interface {
	PrepareBundle(ctx context.Context, job *runner.Job, dir string, x pipeline.BundleExtras) error
	StoreTranscript(ctx context.Context, job *runner.Job, parts [][]byte, extra ...string) (string, error)
	StoreEnvironmentLog(ctx context.Context, job *runner.Job, log []byte, extra ...string) error
}

// RunnerOptions configure a Runner. Driver, Pipeline and StateDir are required.
type RunnerOptions struct {
	Driver Driver
	// Pipeline is the host's pipeline (WorkRoot, GitAuthHelper).
	Pipeline Bundler
	// StateDir is the agent's state dir: runs/<task>/ (the bundle and the VM's out/),
	// gateway-ca/ and logins/.
	StateDir string
	// Spec is the agent's workspace size (WithDefaults): each workspace's, and the most a
	// task's limits.cpus and limits.memory get (taskSize).
	Spec Spec
	// KeepWorkspace stops each workspace instead of destroying it, and keeps runs/<task>/.
	KeepWorkspace bool
	// OpenCode is the agent config's opencode endpoint (the model server and the served model's
	// limits); nil without one, which fails an opencode task.
	OpenCode *config.Endpoint
	// GatewayPort is the gateway's port on the VM's gateway address: workspace.gatewayPort,
	// the one the host's firewall (the pf anchor, the kata nft table) opens.
	// DefaultGatewayPort when zero.
	GatewayPort int
	// Listen opens the gateway's listener on addr; default a TCP listener on it (tests listen
	// elsewhere).
	Listen func(ctx context.Context, addr netip.AddrPort) (net.Listener, error)
	// Margin, Overrun and DownBudget: DefaultMargin, DefaultOverrun and DefaultDownBudget when
	// zero.
	Margin, Overrun, DownBudget time.Duration
	Clock                       clock.Clock
	Logger                      *slog.Logger
}

// Runner runs each leased task in its own workspace VM, behind a gateway that holds every
// credential (supervise.md, "The workspace runner"). It implements runner.Runner.
type Runner struct {
	o      RunnerOptions
	logins login.Store
	// chatgpt refreshes the codex login for every workspace's gateway: one per supervisor, as
	// refresh tokens rotate on use.
	chatgpt *chatgpt.Refresher
	clk     clock.Clock
	log     *slog.Logger
	// newGateway is gateway.New; tests see the Config through it.
	newGateway func(gateway.Config) (*gateway.Gateway, error)

	caMu sync.Mutex
	ca   *ca.CA
}

var _ runner.Runner = (*Runner)(nil)

// NewRunner checks o and fills in the defaults.
func NewRunner(o RunnerOptions) (*Runner, error) {
	switch {
	case o.Driver == nil:
		return nil, errors.New("workspace runner: no Driver")
	case o.Pipeline == nil:
		return nil, errors.New("workspace runner: no Pipeline")
	case !filepath.IsAbs(o.StateDir):
		return nil, fmt.Errorf("workspace runner: StateDir %q must be absolute", o.StateDir)
	case o.GatewayPort < 0 || o.GatewayPort > math.MaxUint16:
		return nil, fmt.Errorf("workspace runner: GatewayPort %d is not a port", o.GatewayPort)
	}
	if o.Listen == nil {
		o.Listen = func(ctx context.Context, a netip.AddrPort) (net.Listener, error) {
			var lc net.ListenConfig
			return lc.Listen(ctx, "tcp", a.String())
		}
	}
	if o.GatewayPort == 0 {
		o.GatewayPort = DefaultGatewayPort
	}
	if o.Margin <= 0 {
		o.Margin = DefaultMargin
	}
	if o.Overrun <= 0 {
		o.Overrun = DefaultOverrun
	}
	if o.DownBudget <= 0 {
		o.DownBudget = DefaultDownBudget
	}
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	logins := login.ForStateDir(o.StateDir)
	ref, err := chatgpt.New(chatgpt.Config{Store: login.ChatGPT{Store: logins}, Clock: o.Clock, Logger: o.Logger})
	if err != nil {
		return nil, fmt.Errorf("workspace runner: %w", err)
	}
	return &Runner{o: o, logins: logins, chatgpt: ref, clk: o.Clock, log: o.Logger, newGateway: gateway.New}, nil
}

// gatewayCA is the agent host's gateway CA, <statedir>/gateway-ca, loaded or made at first use.
func (r *Runner) gatewayCA(ctx context.Context) (*ca.CA, error) {
	r.caMu.Lock()
	defer r.caMu.Unlock()
	if r.ca == nil {
		c, err := ca.LoadOrGenerate(ctx, filepath.Join(r.o.StateDir, "gateway-ca"), r.clk)
		if err != nil {
			return nil, err
		}
		r.ca = c
	}
	return r.ca, nil
}

// Why the VM's run was stopped from outside (context.Cause).
var (
	errOverrun = errors.New("the workspace ran past the task's wall clock")
	errDown    = errors.New("factory-agent run didn't exit within its down budget after its outcome")
)

// Run implements runner.Runner.
func (r *Runner) Run(ctx context.Context, job *runner.Job, sink runner.Sink) (runner.Outcome, error) {
	id := job.TaskID()
	name, err := Name(id)
	if err != nil {
		return runner.Outcome{}, err
	}
	wall := pipeline.DefaultWallClock
	if l := job.Lease.Task.Spec.Limits; l != nil && l.MaxWallClock != "" {
		d, err := l.MaxWallClock.Parse()
		if err != nil || d <= 0 {
			return runner.Outcome{}, fmt.Errorf("limits.maxWallClock %q: invalid", l.MaxWallClock)
		}
		wall = d
	}
	spec, capped, err := taskSize(r.o.Spec, job.Lease.Task.Spec.Limits)
	if err != nil {
		return runner.Outcome{}, err
	}
	start := job.StartedAt
	if start.IsZero() {
		start = r.clk.Now()
	}
	w := &wsRun{r: r, job: job, sink: sink, id: id, name: name, deadline: start.Add(wall - r.o.Margin), spec: spec, capped: capped,
		runDir: filepath.Join(r.o.StateDir, "runs", id), log: r.log.With("task", id, "workspace", name), egress: &egressLog{}}
	// The transcript is uploaded before the workspace is destroyed: a VM slow to stop must not
	// cost the run its transcript.
	out := w.finish(ctx, w.execute(ctx))
	w.release(ctx)
	return out, nil
}

// cappedLimit is a task's limit that asked for more than the agent's workspace.size: Requested is
// the task's value, Granted the agent's, both in limits' form (cpus 12, memory 16Gi).
type cappedLimit struct {
	Limit, Requested, Granted string
}

// taskSize is the workspace's size for a task with limits l (supervise.md, "The workspace
// runner"): agent (WithDefaults: workspace.size) with each of l.CPUs and l.Memory that is set
// and smaller in its place. One that is larger is capped at agent's and returned in capped;
// unset means agent's. l.Memory is parsed as workspace.size.memory is (config.GiB). An invalid
// l (Limits.Validate) is an error.
func taskSize(agent Spec, l *v1alpha1.Limits) (spec Spec, capped []cappedLimit, err error) {
	spec = agent.WithDefaults()
	if l == nil {
		return spec, nil, nil
	}
	if err := l.Validate(); err != nil {
		return Spec{}, nil, fmt.Errorf("limits: %w", err)
	}
	if l.CPUs > 0 {
		if l.CPUs <= spec.CPU {
			spec.CPU = l.CPUs
		} else {
			capped = append(capped, cappedLimit{Limit: "cpus", Requested: strconv.Itoa(l.CPUs), Granted: strconv.Itoa(spec.CPU)})
		}
	}
	if l.Memory != "" {
		if mib := config.GiB(l.Memory) << 10; mib <= spec.MemoryMiB {
			spec.MemoryMiB = mib
		} else {
			capped = append(capped, cappedLimit{Limit: "memory", Requested: l.Memory, Granted: memoryLimit(spec.MemoryMiB)})
		}
	}
	return spec, capped, nil
}

// memoryLimit is mib in limits.memory's form, or in Mi when it isn't a whole number of GiB
// (a RunnerOptions.Spec that didn't come from workspace.size).
func memoryLimit(mib int) string {
	if mib%1024 == 0 {
		return strconv.Itoa(mib>>10) + "Gi"
	}
	return strconv.Itoa(mib) + "Mi"
}

// noteCapped warns, in the agent's log and the run's progress, of each limit taskSize capped.
func (w *wsRun) noteCapped() {
	for _, c := range w.capped {
		w.log.Warn("the task's limit is larger than workspace.size: capped", "limit", c.Limit, "requested", c.Requested, "granted", c.Granted)
		w.sink.Progress(v1alpha1.ProgressEvent{
			At:      w.r.clk.Now().UTC(),
			Kind:    harness.KindMessage,
			Message: fmt.Sprintf("limits.%s %s is larger than the agent's workspace.size: the workspace gets %s", c.Limit, c.Requested, c.Granted),
		})
	}
}

// wsRun is one job's state.
type wsRun struct {
	r        *Runner
	job      *runner.Job
	sink     runner.Sink
	id, name string
	deadline time.Time     // the VM's: the task's wall clock less Margin
	spec     Spec          // the workspace's size (taskSize)
	capped   []cappedLimit // the task's limits taskSize capped: noted at Create
	runDir   string
	log      *slog.Logger

	extra      []string // the model logins' secrets: redacted too
	created    bool     // Create was called: release destroys (or stops) the workspace
	gotOutcome bool     // the VM sent its outcome event (set by exec's relay)
	egress     *egressLog
	gatewayOn  bool   // the gateway served: its records belong in the transcript
	transcript []byte // the VM's transcript, sanitised; nil when it has none
	envLog     []byte // the VM's environment log, capped; nil when it has none
}

// redact redacts s with the job's secrets, the model logins and the token shapes.
func (w *wsRun) redact(s string) string { return pipeline.Redact(w.job, s, w.extra...) }

// failed is a failed Outcome with the pipeline's failed Result, its summary redacted.
func (w *wsRun) failed(reason string, err error) runner.Outcome {
	// The error can quote the VM's Result: untrusted text, at debug only.
	w.log.Warn("workspace run failed", "reason", reason)
	w.log.Debug("workspace run failed", "reason", reason, "err", w.redact(err.Error()))
	res := pipeline.FailedResult(w.id, reason, err, w.redact)
	return runner.Outcome{Status: runner.StatusFailed, Reason: reason, Result: &res}
}

func cancelled() runner.Outcome {
	return runner.Outcome{Status: runner.StatusFailed, Reason: runner.ReasonCancelled}
}

// execute is the lease's sequence up to the outcome; Run releases the workspace after it.
func (w *wsRun) execute(ctx context.Context) runner.Outcome {
	h := w.job.Lease.Task.Spec.Harness
	if h == nil || h.Resolved == nil || h.Resolved.Name == "" {
		return w.failed(runner.ReasonHarnessError, errors.New("the task has no resolved harness"))
	}
	logins, x, err := w.loadLogins(h.Resolved.Name)
	if err != nil {
		return w.failed(runner.ReasonHarnessError, err)
	}
	codex := h.Resolved.Name == config.HarnessCodex
	if codex && w.r.chatgpt.Refused(ctx) != nil {
		return w.loginRefused()
	}
	gwCA, err := w.r.gatewayCA(ctx)
	if err != nil {
		return w.failed(runner.ReasonHarnessError, fmt.Errorf("the gateway CA: %w", err))
	}
	if err := w.freshRunDir(); err != nil {
		return w.failed(runner.ReasonHarnessError, fmt.Errorf("the run directory: %w", err))
	}
	bundle := filepath.Join(w.runDir, "bundle")
	x.CA = gwCA.CertPEM()
	if err := w.r.o.Pipeline.PrepareBundle(ctx, w.job, bundle, x); err != nil {
		if ctx.Err() != nil {
			return cancelled()
		}
		return w.failed(runner.ReasonHarnessError, err)
	}

	d := w.r.o.Driver
	w.created = true
	w.noteCapped()
	if err := d.Create(ctx, w.name, w.spec); err != nil {
		return w.stepFailed(ctx, "create", err)
	}
	netw, err := d.Start(ctx, w.name)
	if err != nil {
		return w.stepFailed(ctx, "start", err)
	}
	gw, proxy, err := w.startGateway(ctx, netw, gwCA, logins)
	if err != nil {
		return w.stepFailed(ctx, "gateway", err)
	}
	defer gw.close()
	// Every Result the run ends with once the gateway has started (a failed or overrun run's
	// too) gets the host's usage: the run used the plan whatever the VM reported.
	out := w.runVM(ctx, bundle, proxy)
	hostUsage(out.Result, h.Resolved, gw.g.PlanUsage(), gw.g.ThreadCostUSD(), w.r.clk.Now())
	if codex && out.Status == runner.StatusFailed && out.Reason != runner.ReasonCancelled && w.r.chatgpt.Err() != nil {
		return w.loginRefused() // the login died during the run
	}
	return out
}

// loginRefused hands a codex task back throttled, for the worker's DefaultThrottle: chatgpt.com's
// auth server refused the login's refresh token for good (chatgpt.ErrPermanent), so every codex
// run here fails with 401s until the owner logs codex in again. The dispatcher then marks codex
// throttled on this agent and gives its tasks to the next harness of the agent's order; the
// first codex lease after the throttle reads the login again (Refresher.Refused), so a login
// stored with factory-agent login codex runs without a restart.
func (w *wsRun) loginRefused() runner.Outcome {
	w.log.Warn("codex is unavailable on this agent: chatgpt.com refused its login; run `codex login`, then `factory-agent login codex`")
	return runner.Outcome{Status: runner.StatusThrottled, Reason: runner.ReasonHarnessError}
}

// runVM puts the bundle in the started workspace, runs the agent there and collects its outcome.
func (w *wsRun) runVM(ctx context.Context, bundle, proxy string) runner.Outcome {
	if err := w.r.o.Driver.Put(ctx, w.name, bundle, BundleDir); err != nil {
		return w.stepFailed(ctx, "put", err)
	}
	remaining := w.deadline.Sub(w.r.clk.Now()).Truncate(time.Second)
	if remaining < time.Second {
		return w.failed(runner.ReasonLimit, errors.New("no wall clock left to start the run"))
	}
	execErr, cause := w.exec(ctx, proxy, remaining)
	switch {
	case ctx.Err() != nil:
		return cancelled()
	case errors.Is(cause, errOverrun) && !w.gotOutcome:
		return w.failed(runner.ReasonLimit, errOverrun)
	}
	// An outcome sent before the backstop stands, as after the down budget.
	return w.collect(ctx, execErr)
}

// maxPlanUtil bounds a plan reading's first and last (0–1, with headroom for a plan used past
// its limit).
const maxPlanUtil = 2

// planWindowLen is each plan window's length: a reading resets at most that far ahead.
var planWindowLen = map[v1alpha1.PlanWindow]time.Duration{
	v1alpha1.PlanFiveHour: 5 * time.Hour,
	v1alpha1.PlanSevenDay: 7 * 24 * time.Hour,
}

// planSkew is the clock skew allowed between the host and the plan's reset times.
const planSkew = time.Minute

// hostUsage sets what the host trusts of the Result's harness usage (gateway.md, "Plan
// readings"): the VM reports it unchecked, and the dispatcher stops offering a harness over its
// quota. Plan usage: only the gateway's for a harness whose readings come from it (gatewayPlan),
// else the gateway's window wins over the VM's; first and last are kept in [0, maxPlanUtil], and
// a reading with an unknown window or a reset past its window's length is dropped. Codex's
// estimatedCostUSD is the gateway's thread cost (nil without one). A Result without a harness
// block gets one when the gateway has readings.
func hostUsage(res *v1alpha1.Result, h *v1alpha1.HarnessResolved, gw []v1alpha1.PlanUsage, threadCost *float64, now time.Time) {
	if res == nil || h == nil {
		return
	}
	codex := h.Name == config.HarnessCodex
	if res.Harness == nil {
		if len(gw) == 0 && (!codex || threadCost == nil) {
			return
		}
		res.Harness = &v1alpha1.ResultHarness{Name: h.Name, Auth: h.Auth}
	}
	vm := res.Harness.PlanUsage
	if gatewayPlan(h) {
		vm = nil
	}
	var out []v1alpha1.PlanUsage
	for _, p := range harness.MergePlanUsage(vm, gw) {
		n, ok := planWindowLen[p.Window]
		if !ok || p.ResetsAt.After(now.Add(n+planSkew)) {
			continue
		}
		p.First, p.Last = min(max(p.First, 0), maxPlanUtil), min(max(p.Last, 0), maxPlanUtil)
		out = append(out, p)
	}
	res.Harness.PlanUsage = out
	if codex {
		res.Harness.Usage.EstimatedCostUSD = threadCost
	}
}

// gatewayPlan reports whether harness h's plan readings come from the gateway: codex, and
// opencode on a ChatGPT login (auth subscription).
func gatewayPlan(h *v1alpha1.HarnessResolved) bool {
	return h.Name == config.HarnessCodex || h.Name == config.HarnessOpenCode && h.Auth == "subscription"
}

// stepFailed fails the run at a driver step, or reports the cancel that stopped it.
func (w *wsRun) stepFailed(ctx context.Context, step string, err error) runner.Outcome {
	if ctx.Err() != nil {
		return cancelled()
	}
	return w.failed(runner.ReasonHarnessError, fmt.Errorf("workspace %s: %w", step, err))
}

// modelLogins are the logins the task's harness needs: the gateway's credential sources.
type modelLogins struct {
	anthropic           func(context.Context) (gateway.AnthropicAuth, error)
	chatgpt             func(context.Context) (gateway.ChatGPTLogin, error)
	chatgptUnauthorized func(ctx context.Context, used string) (gateway.ChatGPTLogin, error)
	model               *gateway.ModelEndpoint
}

// loadLogins checks the harness's login is in the store, keeps its secrets for redaction, and
// returns the gateway's sources (claude's read from the store on every request, codex's from
// the runner's chatgpt.Refresher, opencode's model endpoint from the config's endpoint and the
// stored key) and the bundle's extras: codex's account, or opencode's model limits.
func (w *wsRun) loadLogins(name string) (ml modelLogins, x pipeline.BundleExtras, err error) {
	store := w.r.logins
	switch name {
	case config.HarnessClaudeCode:
		tok, err := store.Claude()
		if err != nil {
			return ml, x, fmt.Errorf("the claude login (run `claude setup-token`, copy its token, then `pbpaste | factory-agent login claude`): %w", err)
		}
		w.extra = append(w.extra, tok)
		return modelLogins{anthropic: func(context.Context) (gateway.AnthropicAuth, error) {
			tok, err := store.Claude()
			return gateway.AnthropicAuth{OAuthToken: tok}, err
		}}, x, nil
	case config.HarnessOpenCode:
		e := w.r.o.OpenCode
		if e == nil {
			return ml, x, errors.New("the opencode endpoint: the agent config's harnesses.opencode has none")
		}
		key, err := store.OpenCode()
		if err != nil {
			return ml, x, fmt.Errorf("the opencode login (pipe the model server's API key to `factory-agent login opencode`): %w", err)
		}
		w.extra = append(w.extra, key)
		u, err := url.Parse(e.URL) // config.Load checked it
		if err != nil {
			return ml, x, errors.New("the opencode endpoint's url doesn't parse")
		}
		roots, err := e.RootCAs()
		if err != nil {
			return ml, x, fmt.Errorf("the opencode endpoint: %w", err)
		}
		x.Model = &runbundle.Model{ContextWindow: e.ContextWindow, MaxOutput: e.MaxOutput}
		return modelLogins{model: &gateway.ModelEndpoint{URL: u, APIKey: key, RootCAs: roots}}, x, nil
	case config.HarnessCodex:
		c, err := store.Codex()
		if err != nil {
			return ml, x, fmt.Errorf("the codex login (run `factory-agent login codex`): %w", err)
		}
		w.extra = append(w.extra, c.AccessToken, c.RefreshToken)
		ref := w.r.chatgpt
		return modelLogins{
			chatgpt: func(ctx context.Context) (gateway.ChatGPTLogin, error) {
				l, err := ref.Current(ctx)
				return gateway.ChatGPTLogin{AccessToken: l.AccessToken, AccountID: l.AccountID}, err
			},
			chatgptUnauthorized: func(ctx context.Context, used string) (gateway.ChatGPTLogin, error) {
				l, err := ref.Unauthorized(ctx, used)
				return gateway.ChatGPTLogin{AccessToken: l.AccessToken, AccountID: l.AccountID}, err
			},
		}, pipeline.BundleExtras{Codex: &runbundle.CodexAccount{AccountID: c.AccountID, UserID: c.UserID, PlanType: c.PlanType}}, nil
	}
	return ml, x, nil
}

// freshRunDir replaces a leftover runs/<task>/ (a killed supervisor's) with an empty one, 0700.
func (w *wsRun) freshRunDir() error {
	if err := os.RemoveAll(w.runDir); err != nil {
		return err
	}
	runs := filepath.Dir(w.runDir)
	if err := os.MkdirAll(runs, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(runs, 0o700); err != nil {
		return err
	}
	return os.Mkdir(w.runDir, 0o700)
}

// release destroys the workspace once Create was called (or stops it with KeepWorkspace) and
// removes runs/<task>/ (kept with KeepWorkspace), on a context the run's cancel doesn't end.
func (w *wsRun) release(parent context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), releaseTimeout)
	defer cancel()
	if !w.created {
		if !w.r.o.KeepWorkspace {
			_ = os.RemoveAll(w.runDir)
		}
		return
	}
	if w.r.o.KeepWorkspace {
		if err := w.r.o.Driver.Stop(ctx, w.name); err != nil {
			w.log.Error("stopping the workspace failed", "err", w.redact(err.Error()))
		}
		w.log.Warn("keeping the workspace and its run directory (--keep-workspace)", "dir", w.runDir)
		return
	}
	if err := w.r.o.Driver.Destroy(ctx, w.name); err != nil {
		w.log.Error("destroying the workspace failed", "err", w.redact(err.Error()))
	}
	if err := os.RemoveAll(w.runDir); err != nil {
		w.log.Error("removing the run directory failed", "dir", w.runDir, "err", err)
	}
}

// runningGateway is a gateway being served.
type runningGateway struct {
	g    *gateway.Gateway
	done chan struct{}
}

func (g *runningGateway) close() {
	_ = g.g.Close()
	<-g.done
}

// startGateway serves the workspace's gateway on <Gateway>:<GatewayPort>, pinned to the VM's
// address, and returns it and the --proxy URL.
func (w *wsRun) startGateway(ctx context.Context, netw Network, gwCA *ca.CA, logins modelLogins) (*runningGateway, string, error) {
	if !netw.VM.IsValid() || !netw.Gateway.IsValid() {
		return nil, "", errors.New("the driver returned no addresses")
	}
	disp, err := url.Parse(w.job.Dispatcher)
	if err != nil {
		return nil, "", fmt.Errorf("the dispatcher URL: %w", err)
	}
	dispToken, err := w.dispatcherToken()
	if err != nil {
		return nil, "", err
	}
	var runID string
	if w.job.Lease.Lease.Run != nil {
		runID = *w.job.Lease.Lease.Run
	}
	g, err := w.r.newGateway(gateway.Config{
		TaskID: w.id, RunID: runID, Clients: []netip.Addr{netw.VM}, CA: gwCA, Git: w.job.Git,
		Dispatcher: disp, DispatcherToken: dispToken, ModelEndpoint: logins.model,
		Anthropic: logins.anthropic, ChatGPT: logins.chatgpt, ChatGPTUnauthorized: logins.chatgptUnauthorized,
		Egress: taskEgress(w.job.Lease.Task.Spec.Environment),
		Sink:   w.egress, Clock: w.r.clk, Logger: w.log,
	})
	if err != nil {
		return nil, "", err
	}
	addr := netip.AddrPortFrom(netw.Gateway, uint16(w.r.o.GatewayPort)) //nolint:gosec // NewRunner checked it is a port
	ln, err := w.r.o.Listen(ctx, addr)
	if err != nil {
		_ = g.Close()
		return nil, "", fmt.Errorf("listen on %s: %w", addr, err)
	}
	rg := &runningGateway{g: g, done: make(chan struct{})}
	go func() {
		defer close(rg.done)
		if err := g.Serve(context.WithoutCancel(ctx), ln); err != nil {
			w.log.Error("the gateway stopped", "err", err)
		}
	}()
	w.gatewayOn = true
	return rg, "http://" + addr.String(), nil
}

// dispatcherToken is the gateway's DispatcherToken: the lease's run token, which lives exactly
// as long as the lease. A lease without one (a dispatcher from before run tokens) gets the
// agent token, read on every request, so a mixed rollout works.
func (w *wsRun) dispatcherToken() (func() string, error) {
	if rt := w.job.Lease.RunToken; rt != nil && *rt != "" {
		tok := *rt
		return func() string { return tok }, nil
	}
	if w.job.AgentToken == nil {
		return nil, errors.New("the job has no run or agent token for the dispatcher route")
	}
	w.log.Debug("the lease has no run token: the gateway sends the agent token to the dispatcher")
	return w.job.AgentToken, nil
}

// taskEgress is the gateway's egress policy from the Task's spec.environment.egress (the
// compiler's copy of the TaskSpec's workspace.environment.egress): no environment or no egress
// is the zero Egress, ModeDefault. The gateway's own hosts (the models, github.com and
// api.github.com, the dispatcher) are never subject to the mode.
func taskEgress(env *v1alpha1.EnvironmentSpec) policy.Egress {
	if env == nil || env.Egress == nil {
		return policy.Egress{}
	}
	return policy.Egress{Mode: env.Egress.Mode, AllowHosts: env.Egress.Allow}
}

// exec runs factory-agent run in the VM and relays its events until it exits. It stops the run
// (Exec's SIGTERM) when ctx ends, when the VM's deadline plus Overrun has passed, and when the
// run hasn't exited DownBudget after its outcome event; cause says which of the last two.
func (w *wsRun) exec(ctx context.Context, proxy string, remaining time.Duration) (error, error) {
	argv := []string{AgentCommand, "run", "--bundle", BundleDir, "--system-setup", "on",
		"--proxy", proxy, "--remaining", remaining.String()}
	execCtx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	hard := w.r.clk.NewTimerAt(w.deadline.Add(w.r.o.Overrun))
	defer hard.Stop()
	go func() {
		select {
		case <-hard.C():
			stop(errOverrun)
		case <-execCtx.Done():
		}
	}()

	pr, pw := io.Pipe()
	relayed := make(chan struct{})
	go func() {
		defer close(relayed)
		w.relay(pr, func() {
			w.gotOutcome = true
			t := w.r.clk.NewTimer(w.r.o.DownBudget)
			go func() {
				defer t.Stop()
				select {
				case <-t.C():
					stop(errDown)
				case <-execCtx.Done():
				}
			}()
		})
	}()
	stderr := &capBuffer{max: maxStderr}
	w.log.Info("factory-agent run starting in the workspace", "remaining", remaining)
	err := w.r.o.Driver.Exec(execCtx, w.name, argv, nil, pw, stderr)
	_ = pw.Close()
	<-relayed
	if err != nil {
		w.log.Debug("factory-agent run's stderr", "stderr", w.redact(stderr.String()))
	}
	return err, context.Cause(execCtx)
}

// relay decodes the VM's events into the sink: progress (rebuilt: a known kind, the message
// redacted and cut, stamped now, no data) and usage; steps go to the log at debug (VM text). outcome is called once, at the outcome
// event. It drains r to the end, so Exec never blocks on it.
func (w *wsRun) relay(r io.Reader, outcome func()) {
	defer func() { _, _ = io.Copy(io.Discard, r) }()
	dec := runbundle.NewDecoder(r)
	seen := false
	for {
		e, err := dec.Next()
		if errors.Is(err, io.EOF) {
			return
		}
		var verr *runbundle.ValidationError
		if errors.As(err, &verr) {
			w.log.Debug("a workspace event was refused", "err", err)
			continue
		}
		if err != nil {
			w.log.Warn("reading the workspace's events failed", "err", err)
			return
		}
		switch e.Type {
		case runbundle.EventProgress:
			// Rebuilt on the host: a known kind, the message redacted and cut, no Data.
			kind := e.Progress.Kind
			switch kind {
			case harness.KindTurn, harness.KindTool, harness.KindMessage, harness.KindError:
			default:
				kind = harness.KindMessage
			}
			w.sink.Progress(v1alpha1.ProgressEvent{
				At:      w.r.clk.Now().UTC(),
				Kind:    kind,
				Message: truncate(w.redact(e.Progress.Message), harness.MaxSummary),
			})
		case runbundle.EventUsage:
			w.sink.Usage(runbundle.RunnerUsage(*e.Usage))
		case runbundle.EventStep:
			w.log.Debug("workspace step", "step", w.redact(e.Step.Name), "state", e.Step.State, "ms", e.Step.MS, "err", w.redact(e.Step.Error))
		case runbundle.EventOutcome:
			if !seen {
				seen = true
				outcome()
			}
		}
	}
}

// collected are the files of the VM's out/ the host reads: the outcome, the transcript it
// names and, when the TaskSpec has an environment, its log (optional: a missing file is
// skipped). out/ is the agent's $FACTORY_OUT too, so its scratch (recordings, frames) stays in
// the VM, and no size of it can fail a run's collect.
var collected = []string{runbundle.OutcomeFile, runbundle.TranscriptFile, runbundle.EnvironmentLog}

// collect gets the outcome files of the VM's out/ and turns them into the Outcome, re-checked
// on the host.
func (w *wsRun) collect(ctx context.Context, execErr error) runner.Outcome {
	out := filepath.Join(w.runDir, "out")
	if err := w.r.o.Driver.Get(ctx, w.name, VMOutDir, out, collected...); err != nil {
		if ctx.Err() != nil {
			return cancelled()
		}
		return w.failed(runner.ReasonHarnessError, noOutcome(execErr, fmt.Errorf("collect out/: %w", err)))
	}
	o, err := runbundle.ReadOutcome(out, w.r.clk.Now())
	if err != nil {
		return w.failed(runner.ReasonHarnessError, noOutcome(execErr, err))
	}
	if o.Transcript != "" {
		w.transcript = readTranscript(out)
	}
	w.envLog = readEnvironmentLog(out)
	return w.check(o)
}

// noOutcome is the error of a run whose outcome is missing or refused, with the exit status.
func noOutcome(execErr, err error) error {
	if execErr != nil {
		return fmt.Errorf("the workspace returned no valid outcome (factory-agent run: %w): %w", execErr, err)
	}
	return fmt.Errorf("the workspace returned no valid outcome: %w", err)
}

// check re-validates the VM's outcome (ReadOutcome checked its shape and clamped its throttle):
// a throttled or cancelled outcome carries no Result; any other needs one for this task, with
// the outcome's status, valid against the schema the host fetched (the bundle's) and the task's
// outcomes.
func (w *wsRun) check(o runbundle.Outcome) runner.Outcome {
	out := o.Runner()
	if out.Status == runner.StatusThrottled || out.Reason == runner.ReasonCancelled {
		out.Result = nil
		return out
	}
	res := out.Result
	switch {
	case res == nil:
		return w.failed(runner.ReasonHarnessError, fmt.Errorf("the workspace's %s outcome has no result", out.Status))
	case res.Task != w.id:
		return w.failed(runner.ReasonInvalidResult, errors.New("the workspace's result is another task's"))
	case string(res.Status) != out.Status:
		return w.failed(runner.ReasonInvalidResult, errors.New("the workspace's result status differs from its outcome's"))
	}
	doc, err := json.Marshal(res)
	if err != nil {
		return w.failed(runner.ReasonInvalidResult, fmt.Errorf("the workspace's result: %w", err))
	}
	b, err := runbundle.Read(filepath.Join(w.runDir, "bundle"))
	if err != nil {
		return w.failed(runner.ReasonHarnessError, fmt.Errorf("the run bundle: %w", err))
	}
	t := w.job.Lease.Task
	var outcomes []string
	if t.Spec.Output != nil {
		outcomes = t.Spec.Output.Outcomes
	}
	if problems := pipeline.ValidateResult(w.id, t.Spec.TaskSpec.Name, b.OutputSchema, outcomes, doc); len(problems) > 0 {
		return w.failed(runner.ReasonInvalidResult, fmt.Errorf("the workspace's result is invalid: %s", strings.Join(problems, "; ")))
	}
	return out
}

// finish uploads the environment log and the transcript (the VM's, sanitised, then the
// gateway's egress records), unless ctx is done (the worker reports nothing then), and returns
// out with the transcript's reference.
func (w *wsRun) finish(ctx context.Context, out runner.Outcome) runner.Outcome {
	if ctx.Err() != nil {
		return out
	}
	if w.envLog != nil {
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), uploadTimeout)
		err := w.r.o.Pipeline.StoreEnvironmentLog(uctx, w.job, w.envLog, w.extra...)
		cancel()
		if err != nil {
			w.log.Warn("environment log not uploaded", "err", w.redact(err.Error()))
		}
	}
	var parts [][]byte
	if w.transcript != nil {
		parts = append(parts, w.transcript)
	}
	if w.gatewayOn {
		if p := w.egress.part(); len(p) > 0 {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return out
	}
	uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), uploadTimeout)
	defer cancel()
	ref, err := w.r.o.Pipeline.StoreTranscript(uctx, w.job, parts, w.extra...)
	if err != nil {
		w.log.Warn("transcript not uploaded", "err", w.redact(err.Error()))
		return out
	}
	if ref != "" {
		w.log.Info("transcript uploaded")
	}
	out.TranscriptRef = ref
	return out
}

// TranscriptNote is the transcript line the runner writes about the VM's transcript: lines it
// dropped (over the line cap, or a host-only line the VM forged) or why it has none.
const TranscriptNote = "factory.workspace-transcript"

// hostOnlyTypes are the transcript line types only the host writes: the gateway's and the
// runner's. A VM line with one of them, under any case of the "type" key, is dropped.
var hostOnlyTypes = []string{gateway.RecordType, egressDroppedType, TranscriptNote}

// egressDroppedType is egressLog's count of the records it dropped.
const egressDroppedType = "factory.egress-dropped"

// vmLine is a VM transcript line as uploaded: a JSON object re-marshalled from its decoded keys
// (so what was checked is what is stored), any other line as it is (StoreTranscript wraps a
// non-JSON one); forged when a key that EqualFolds "type" holds a host-only type.
func vmLine(line []byte) (out []byte, forged bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(line, &m) != nil || m == nil {
		return line, false
	}
	for k, v := range m {
		var t string
		if strings.EqualFold(k, "type") && json.Unmarshal(v, &t) == nil && slices.Contains(hostOnlyTypes, t) {
			return nil, true
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return line, false
	}
	return append(b, '\n'), false
}

// readTranscript reads the VM's out/transcript.jsonl.gz (untrusted): a regular file inside
// out/, gunzipped up to maxTranscriptRaw, without lines over maxTranscriptLine and without
// host-only lines (vmLine: only the gateway and the runner write those). What it dropped, or why it read
// nothing, is a TranscriptNote line at the end. The redaction and the cap are StoreTranscript's.
func readTranscript(outDir string) []byte {
	note := func(m map[string]any) []byte {
		m["type"] = TranscriptNote
		b, _ := json.Marshal(m)
		return append(b, '\n')
	}
	root, err := os.OpenRoot(outDir)
	if err != nil {
		return note(map[string]any{"error": "out/ can't be opened"})
	}
	defer func() { _ = root.Close() }()
	fi, err := root.Lstat(runbundle.TranscriptFile)
	if err != nil || !fi.Mode().IsRegular() {
		return note(map[string]any{"error": "the transcript is not a regular file"})
	}
	f, err := root.Open(runbundle.TranscriptFile)
	if err != nil {
		return note(map[string]any{"error": "the transcript can't be opened"})
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return note(map[string]any{"error": "the transcript is not gzip"})
	}
	br := bufio.NewReaderSize(io.LimitReader(zr, maxTranscriptRaw), maxTranscriptLine)
	var buf bytes.Buffer
	long, forged := 0, 0
	for {
		line, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = br.ReadSlice('\n')
			}
			long++
			if err != nil {
				break
			}
			continue
		}
		if len(bytes.TrimSpace(line)) > 0 {
			if l, bad := vmLine(line); bad {
				forged++
			} else {
				buf.Write(l)
				if l[len(l)-1] != '\n' {
					buf.WriteByte('\n')
				}
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				m := map[string]any{"error": "the transcript is truncated or corrupt"}
				if long+forged > 0 {
					m["droppedLines"], m["forgedLines"] = long, forged
				}
				buf.Write(note(m))
				return buf.Bytes()
			}
			break
		}
	}
	if long+forged > 0 {
		buf.Write(note(map[string]any{"droppedLines": long, "forgedLines": forged}))
	}
	return buf.Bytes()
}

// readEnvironmentLog reads the VM's out/environment.log (untrusted): a regular file inside
// out/, at most pipeline.MaxEnvironmentLog bytes of it (StoreEnvironmentLog redacts it and
// cuts it on a line). nil when there is none.
func readEnvironmentLog(outDir string) []byte {
	root, err := os.OpenRoot(outDir)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	fi, err := root.Lstat(runbundle.EnvironmentLog)
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	f, err := root.Open(runbundle.EnvironmentLog)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, pipeline.MaxEnvironmentLog+1))
	if err != nil || len(b) == 0 {
		return nil
	}
	return b
}

// egressLog is the gateway's Sink: its records as factory.egress transcript lines, in order,
// up to maxEgressRecords.
type egressLog struct {
	mu      sync.Mutex
	lines   [][]byte
	dropped int
}

var _ gateway.Sink = (*egressLog)(nil)

// Egress implements gateway.Sink.
func (l *egressLog) Egress(r gateway.Record) {
	b, err := json.Marshal(r)
	l.mu.Lock()
	defer l.mu.Unlock()
	if err != nil || len(l.lines) >= maxEgressRecords {
		l.dropped++
		return
	}
	l.lines = append(l.lines, append(b, '\n'))
}

// part is the records as one transcript part, with a count of the dropped ones.
func (l *egressLog) part() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := bytes.Join(l.lines, nil)
	if l.dropped > 0 {
		b = append(b, []byte(`{"type":"`+egressDroppedType+`","dropped":`+strconv.Itoa(l.dropped)+"}\n")...)
	}
	return b
}

// capBuffer keeps the first max bytes written to it.
type capBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (c *capBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := c.max - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (c *capBuffer) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

// truncate cuts s to n bytes on a rune boundary.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
