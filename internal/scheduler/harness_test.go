package scheduler

import (
	"fmt"
	"log/slog"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/controllers"
	"github.com/ContainerSolutions/factory/internal/patterns"
)

// unpinned drops the implement TaskSpec's default harness and allows codex and claude-code:
// its tasks take the agent's first available offer.
func unpinned(e *env) {
	ts := e.cat.TaskSpecs["implement"]
	ts.Default = nil
	ts.Constraints = []patterns.Constraint{{Harness: "codex"}, {Harness: "claude-code"}}
}

// throttle throttles agent's harness h until.
func (e *env) throttle(agent, h string, until time.Time) {
	e.t.Helper()
	if _, err := e.s.syncAgent(e.ctx, agent, func(a *v1alpha1.Agent) bool {
		throttleHarness(a, h, until, e.clk.Now())
		return true
	}); err != nil {
		e.t.Fatal(err)
	}
}

func withQuota(off v1alpha1.HarnessOffer, q v1alpha1.HarnessQuota) v1alpha1.HarnessOffer {
	off.Quota = &q
	return off
}

// TestHarnessAvailability: a harness that is throttled or over its quota is skipped; a task
// that pins its harness waits (harness-unavailable).
func TestHarnessAvailability(t *testing.T) {
	unlimited := &v1alpha1.Lending{Unlimited: true, MaxConcurrent: 1}
	tests := []struct {
		name    string
		spec    string
		offers  []v1alpha1.HarnessOffer
		setup   func(e *env, agent string)
		want    string // the reason; "" leases
		harness string // the harness leased
	}{
		{"unpinned/first offer", "implement", nil, func(e *env, _ string) { unpinned(e) }, "", "codex"},
		{"unpinned/throttled skipped", "implement", nil, func(e *env, a string) {
			unpinned(e)
			e.throttle(a, "codex", t0.Add(time.Hour))
		}, "", "claude-code"},
		{"unpinned/throttle passed", "implement", nil, func(e *env, a string) {
			unpinned(e)
			e.throttle(a, "codex", t0.Add(time.Minute))
			e.clk.Advance(2 * time.Minute)
		}, "", "codex"},
		{"unpinned/runs quota skipped", "implement", []v1alpha1.HarnessOffer{withQuota(codexOffer, v1alpha1.HarnessQuota{MaxRunsPerDay: 2}), claudeOffer}, func(e *env, a string) {
			unpinned(e)
			e.setCounter(ScopeHarness, a+".codex", v1alpha1.BudgetCounterStatus{Runs: 2})
		}, "", "claude-code"},
		{"unpinned/runs quota left", "implement", []v1alpha1.HarnessOffer{withQuota(codexOffer, v1alpha1.HarnessQuota{MaxRunsPerDay: 2}), claudeOffer}, func(e *env, a string) {
			unpinned(e)
			e.setCounter(ScopeHarness, a+".codex", v1alpha1.BudgetCounterStatus{Runs: 1})
		}, "", "codex"},
		{"unpinned/all unavailable", "implement", []v1alpha1.HarnessOffer{withQuota(codexOffer, v1alpha1.HarnessQuota{MaxTokensPerDay: 100}), claudeOffer}, func(e *env, a string) {
			unpinned(e)
			e.setCounter(ScopeHarness, a+".codex", v1alpha1.BudgetCounterStatus{Tokens: 100})
			e.throttle(a, "claude-code", t0.Add(time.Hour))
		}, ReasonHarnessUnavailable, ""},
		{"pinned/throttled waits", "docs-review", nil, func(e *env, a string) {
			e.throttle(a, "claude-code", t0.Add(time.Hour))
		}, ReasonHarnessUnavailable, ""},
		{"pinned/usd quota waits", "docs-review", []v1alpha1.HarnessOffer{codexOffer, withQuota(claudeOffer, v1alpha1.HarnessQuota{MaxUSDPerDay: 10})}, func(e *env, a string) {
			e.setCounter(ScopeHarness, a+".claude-code", v1alpha1.BudgetCounterStatus{USD: 10})
		}, ReasonHarnessUnavailable, ""},
		{"pinned/plan share spent", "docs-review", []v1alpha1.HarnessOffer{codexOffer, withQuota(claudeOffer, v1alpha1.HarnessQuota{MaxWeeklyPlanShare: 0.1})}, func(e *env, a string) {
			e.setPlanShare(a, "claude-code", 0.1, t0.Add(24*time.Hour))
		}, ReasonHarnessUnavailable, ""},
		{"pinned/plan share window reset", "docs-review", []v1alpha1.HarnessOffer{codexOffer, withQuota(claudeOffer, v1alpha1.HarnessQuota{MaxWeeklyPlanShare: 0.1})}, func(e *env, a string) {
			e.setPlanShare(a, "claude-code", 0.1, t0.Add(-time.Hour))
		}, "", "claude-code"},
		{"pinned/other harness throttled", "docs-review", nil, func(e *env, a string) {
			e.throttle(a, "codex", t0.Add(time.Hour))
		}, "", "claude-code"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			a, _ := e.register("gus", "mbp", unlimited, tt.offers...)
			tt.setup(e, a)
			task := e.task("tsk_a", tt.spec, nil).Metadata.ID
			if got := e.explain(task, a); got != tt.want {
				t.Fatalf("Explain = %q, want %q", got, tt.want)
			}
			g := e.lease(a)
			if tt.want != "" {
				if g != nil {
					t.Fatalf("leased %s, want nothing", grantTask(g))
				}
				return
			}
			if grantTask(g) != task {
				t.Fatalf("leased %s, want %s", grantTask(g), task)
			}
			if got := g.Task.Spec.Harness.Resolved.Name; got != tt.harness {
				t.Fatalf("harness = %s, want %s", got, tt.harness)
			}
		})
	}
}

// onHarness makes a task already held by agent, in phase, resolved to harness h.
func onHarness(agent, h string, phase v1alpha1.TaskPhase) func(*v1alpha1.Task) {
	return func(t *v1alpha1.Task) {
		running(agent)(t)
		t.Status.Phase = phase
		t.Spec.Harness = &v1alpha1.TaskHarness{Resolved: &v1alpha1.HarnessResolved{Name: h}}
	}
}

// roomFor lets the PoC pool's agents and its queue hold n tasks each.
func roomFor(e *env, n int) {
	e.cat.Pools[pocPool].Spec.Lease.MaxTasksPerAgent = n
	e.cat.Queues[pocQueue].Spec.Concurrency = n
}

// TestHarnessMaxConcurrent: a harness with quota.maxConcurrent tasks active on the agent
// (Leased, Running or Cancelling) is unavailable: an unpinned task takes the next offer, a
// pinned one waits. 0 is no cap, and only the harness's own tasks count.
func TestHarnessMaxConcurrent(t *testing.T) {
	lending := &v1alpha1.Lending{Unlimited: true, MaxConcurrent: 4}
	codexCap := func(n int) []v1alpha1.HarnessOffer {
		return []v1alpha1.HarnessOffer{withQuota(codexOffer, v1alpha1.HarnessQuota{MaxConcurrent: n}), claudeOffer}
	}
	claudeCap := func(n int) []v1alpha1.HarnessOffer {
		return []v1alpha1.HarnessOffer{codexOffer, withQuota(claudeOffer, v1alpha1.HarnessQuota{MaxConcurrent: n})}
	}
	tests := []struct {
		name    string
		spec    string
		offers  []v1alpha1.HarnessOffer
		active  map[string]v1alpha1.TaskPhase // task id -> phase, on the capped harness
		on      string                        // the active tasks' harness
		want    string                        // the reason; "" leases
		harness string                        // the harness leased
	}{
		{"unpinned/cap reached falls back", "implement", codexCap(1), map[string]v1alpha1.TaskPhase{"tsk_r1": v1alpha1.TaskRunning}, "codex", "", "claude-code"},
		{"unpinned/leased counts", "implement", codexCap(1), map[string]v1alpha1.TaskPhase{"tsk_r1": v1alpha1.TaskLeased}, "codex", "", "claude-code"},
		{"unpinned/cancelling counts", "implement", codexCap(1), map[string]v1alpha1.TaskPhase{"tsk_r1": v1alpha1.TaskCancelling}, "codex", "", "claude-code"},
		{"unpinned/under cap", "implement", codexCap(2), map[string]v1alpha1.TaskPhase{"tsk_r1": v1alpha1.TaskRunning}, "codex", "", "codex"},
		{"unpinned/cap 0 is no cap", "implement", codexCap(0), map[string]v1alpha1.TaskPhase{"tsk_r1": v1alpha1.TaskRunning, "tsk_r2": v1alpha1.TaskRunning}, "codex", "", "codex"},
		{"pinned/cap reached waits", "docs-review", claudeCap(1), map[string]v1alpha1.TaskPhase{"tsk_r1": v1alpha1.TaskRunning}, "claude-code", ReasonHarnessUnavailable, ""},
		{"pinned/other harness's tasks don't count", "docs-review", claudeCap(1), map[string]v1alpha1.TaskPhase{"tsk_r1": v1alpha1.TaskRunning, "tsk_r2": v1alpha1.TaskRunning}, "codex", "", "claude-code"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			unpinned(e)
			roomFor(e, 4)
			a, _ := e.register("gus", "mbp", lending, tt.offers...)
			for id, phase := range tt.active {
				e.task(id, "implement", onHarness(a, tt.on, phase))
			}
			task := e.task("tsk_a", tt.spec, nil).Metadata.ID
			if got := e.explain(task, a); got != tt.want {
				t.Fatalf("Explain = %q, want %q", got, tt.want)
			}
			g := e.lease(a)
			if tt.want != "" {
				if g != nil {
					t.Fatalf("leased %s, want nothing", grantTask(g))
				}
				return
			}
			if grantTask(g) != task {
				t.Fatalf("leased %s, want %s", grantTask(g), task)
			}
			if got := g.Task.Spec.Harness.Resolved.Name; got != tt.harness {
				t.Fatalf("harness = %s, want %s", got, tt.harness)
			}
		})
	}
}

// TestHarnessMaxConcurrentLeasesInARow: each lease counts toward the cap of the next, so an
// agent with room for three tasks takes one per harness and then waits.
func TestHarnessMaxConcurrentLeasesInARow(t *testing.T) {
	e := newEnv(t)
	unpinned(e)
	roomFor(e, 3)
	a, _ := e.register("gus", "mbp", &v1alpha1.Lending{Unlimited: true, MaxConcurrent: 3},
		withQuota(codexOffer, v1alpha1.HarnessQuota{MaxConcurrent: 1}), withQuota(claudeOffer, v1alpha1.HarnessQuota{MaxConcurrent: 1}))
	for _, id := range []string{"tsk_1", "tsk_2", "tsk_3"} {
		e.task(id, "implement", nil)
	}
	var got []string
	for range 2 {
		g := e.lease(a)
		if g == nil {
			t.Fatalf("leased nothing after %v", got)
		}
		got = append(got, g.Task.Spec.Harness.Resolved.Name)
	}
	if want := []string{"codex", "claude-code"}; !slices.Equal(got, want) {
		t.Fatalf("harnesses = %v, want %v", got, want)
	}
	if g := e.lease(a); g != nil {
		t.Fatalf("leased %s on %s past both harnesses' maxConcurrent", grantTask(g), g.Task.Spec.Harness.Resolved.Name)
	}
	if r := e.explain("tsk_3", a); r != ReasonHarnessUnavailable {
		t.Fatalf("Explain = %q, want %q", r, ReasonHarnessUnavailable)
	}
}

func (e *env) setPlanShare(agent, h string, share float64, resetsAt time.Time) {
	e.t.Helper()
	if _, err := e.s.syncAgent(e.ctx, agent, func(a *v1alpha1.Agent) bool {
		hs := a.Status.Harnesses[h]
		hs.PlanShare = &v1alpha1.PlanShare{Window: v1alpha1.PlanSevenDay, Share: share, ResetsAt: resetsAt}
		a.Status.Harnesses[h] = hs
		return true
	}); err != nil {
		e.t.Fatal(err)
	}
}

// TestHarnessThrottle: a throttled abandon with a harness throttles that harness only; the
// agent goes Throttled when every harness it offers is, until the earliest reset; without a
// harness the whole agent is.
func TestHarnessThrottle(t *testing.T) {
	tests := []struct {
		name      string
		throttled map[string]time.Duration // already throttled before the abandon
		harness   string                   // the abandon's
		wantPhase v1alpha1.AgentPhase
		wantUntil time.Duration // the agent's, when Throttled
	}{
		{"one harness", nil, "codex", v1alpha1.AgentReady, 0},
		{"the last harness", map[string]time.Duration{"claude-code": 30 * time.Minute}, "codex", v1alpha1.AgentThrottled, 30 * time.Minute},
		{"no harness", nil, "", v1alpha1.AgentThrottled, time.Hour},
		{"a harness not offered", nil, "opencode", v1alpha1.AgentThrottled, time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			unpinned(e)
			a, _ := e.register("gus", "mbp", &v1alpha1.Lending{Unlimited: true})
			for h, d := range tt.throttled {
				e.throttle(a, h, t0.Add(d))
			}
			e.task("tsk_a", "implement", nil)
			g := e.mustLease(a, "tsk_a")
			if err := e.s.Abandon(e.ctx, a, g.Lease.ID, AbandonRequest{
				Reason: controllers.AbandonThrottled, Until: t0.Add(time.Hour), Harness: tt.harness,
			}); err != nil {
				t.Fatal(err)
			}
			st := e.getAgent(a).Status
			if st.Phase != tt.wantPhase {
				t.Fatalf("phase = %s, want %s", st.Phase, tt.wantPhase)
			}
			if tt.wantPhase == v1alpha1.AgentThrottled && (st.ThrottledUntil == nil || !st.ThrottledUntil.Equal(t0.Add(tt.wantUntil))) {
				t.Fatalf("throttledUntil = %v, want %v", st.ThrottledUntil, t0.Add(tt.wantUntil))
			}
			if tt.harness == "codex" {
				if u := st.Harnesses["codex"].ThrottledUntil; u == nil || !u.Equal(t0.Add(time.Hour)) {
					t.Fatalf("codex throttledUntil = %v", u)
				}
			}
			if e.getTask("tsk_a").Status.Phase != v1alpha1.TaskPending {
				t.Fatal("the task isn't Pending again")
			}
			// Every throttle passes: Refresh ends them.
			e.clk.Advance(2 * time.Hour)
			if err := e.s.Refresh(e.ctx); err != nil {
				t.Fatal(err)
			}
			st = e.getAgent(a).Status
			if st.Phase != v1alpha1.AgentReady || st.ThrottledUntil != nil {
				t.Fatalf("after the reset: phase %s, until %v", st.Phase, st.ThrottledUntil)
			}
			for h, hs := range st.Harnesses {
				if hs.ThrottledUntil != nil {
					t.Fatalf("after the reset: %s still throttled until %v", h, hs.ThrottledUntil)
				}
			}
		})
	}
}

// TestHarnessCounters: a run is charged to its harness's day (runs at lease; tokens and
// costUSD, else estimatedCostUSD, at complete), mirrored on status.harnesses, and its
// seven-day plan usage adds to the plan share until the window's resetsAt moves later.
func TestHarnessCounters(t *testing.T) {
	e := newEnv(t)
	unpinned(e)
	a, _ := e.register("gus", "mbp", &v1alpha1.Lending{Unlimited: true}, codexOffer, claudeOffer)
	resets := t0.Add(72 * time.Hour)
	run := func(id string, u v1alpha1.Usage, plan ...v1alpha1.PlanUsage) {
		t.Helper()
		e.task(id, "implement", nil)
		g := e.mustLease(a, id)
		if _, err := e.s.Complete(e.ctx, a, g.Lease.ID, v1alpha1.Result{
			Status: v1alpha1.ResultDone, Harness: &v1alpha1.ResultHarness{Usage: u, PlanUsage: plan},
		}); err != nil {
			t.Fatal(err)
		}
	}
	run("tsk_1", v1alpha1.Usage{InputTokens: 100, OutputTokens: 20, EstimatedCostUSD: ptr(1.5)},
		v1alpha1.PlanUsage{Window: v1alpha1.PlanFiveHour, First: 0.1, Last: 0.5, ResetsAt: t0.Add(time.Hour)},
		v1alpha1.PlanUsage{Window: v1alpha1.PlanSevenDay, First: 0.2, Last: 0.25, ResetsAt: resets})
	run("tsk_2", v1alpha1.Usage{InputTokens: 10, CostUSD: ptr(2.0), EstimatedCostUSD: ptr(9.0)},
		v1alpha1.PlanUsage{Window: v1alpha1.PlanSevenDay, First: 0.25, Last: 0.3, ResetsAt: resets})

	if c := e.counter(ScopeHarness, a+".codex"); c != (v1alpha1.BudgetCounterStatus{Runs: 2, Tokens: 130, USD: 3.5}) {
		t.Fatalf("codex counter = %+v", c)
	}
	if c := e.counter(ScopeQueue, pocQueue); c.USD != 0 {
		t.Fatalf("a subscription run's cost reached the queue budget: %+v", c)
	}
	hs := e.getAgent(a).Status.Harnesses
	if got := hs["codex"].Today; got != (v1alpha1.HarnessUsage{Runs: 2, Tokens: 130, USD: 3.5}) {
		t.Fatalf("codex today = %+v", got)
	}
	if got := hs["claude-code"].Today; got != (v1alpha1.HarnessUsage{}) {
		t.Fatalf("claude-code today = %+v", got)
	}
	if p := hs["codex"].PlanShare; p == nil || p.Window != v1alpha1.PlanSevenDay || !p.ResetsAt.Equal(resets) || p.Share < 0.0999 || p.Share > 0.1001 {
		t.Fatalf("plan share = %+v, want 0.1 until %v", p, resets)
	}

	// The window reset: the share starts over.
	run("tsk_3", v1alpha1.Usage{}, v1alpha1.PlanUsage{Window: v1alpha1.PlanSevenDay, First: 0.01, Last: 0.03, ResetsAt: resets.Add(7 * 24 * time.Hour)})
	if p := e.getAgent(a).Status.Harnesses["codex"].PlanShare; p == nil || p.Share < 0.0199 || p.Share > 0.0201 {
		t.Fatalf("plan share after the reset = %+v, want 0.02", p)
	}

	// A harness block without usage totals (the agent's host made it for a failed run's gateway
	// readings): the heartbeats stand, without the top-up's warning.
	e.task("tsk_4", "implement", nil)
	g := e.mustLease(a, "tsk_4")
	if _, err := e.s.Heartbeat(e.ctx, a, g.Lease.ID, HeartbeatRequest{Usage: &UsageDelta{InputTokens: 7}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Complete(e.ctx, a, g.Lease.ID, v1alpha1.Result{Status: v1alpha1.ResultFailed, Harness: &v1alpha1.ResultHarness{Name: "codex"}}); err != nil {
		t.Fatal(err)
	}
	if c := e.counter(ScopeHarness, a+".codex"); c.Tokens != 137 || len(e.logs.find(slog.LevelWarn, "heartbeat usage exceeds the result's total")) != 0 {
		t.Fatalf("codex counter = %+v after an unreported total (want 137 tokens), or the top-up warned", c)
	}

	// The next UTC day: today follows the new counter.
	e.clk.Advance(24 * time.Hour)
	if err := e.s.Refresh(e.ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.getAgent(a).Status.Harnesses["codex"].Today; got != (v1alpha1.HarnessUsage{}) {
		t.Fatalf("codex today on the next day = %+v", got)
	}
}

// TestPlanShare: each run's seven-day reading adds only the plan use above the highest
// reading counted in the window, so overlapping runs on one harness count it once; a later
// resetsAt starts the window over, and a late run from an older window changes nothing.
func TestPlanShare(t *testing.T) {
	r := t0.Add(72 * time.Hour)
	next := r.Add(7 * 24 * time.Hour)
	read := func(first, last float64, resets time.Time) v1alpha1.PlanUsage {
		return v1alpha1.PlanUsage{Window: v1alpha1.PlanSevenDay, First: first, Last: last, ResetsAt: resets}
	}
	tests := []struct {
		name  string
		runs  []v1alpha1.PlanUsage
		share float64
		high  float64
		reset time.Time
	}{
		{"one run", []v1alpha1.PlanUsage{read(0.2, 0.25, r)}, 0.05, 0.25, r},
		{"runs one after another", []v1alpha1.PlanUsage{read(0.2, 0.25, r), read(0.25, 0.3, r)}, 0.1, 0.3, r},
		{"two overlapping runs", []v1alpha1.PlanUsage{read(0.2, 0.3, r), read(0.2, 0.3, r)}, 0.1, 0.3, r},
		{"overlapping, the second ends later", []v1alpha1.PlanUsage{read(0.2, 0.3, r), read(0.25, 0.35, r)}, 0.15, 0.35, r},
		{"the window reset", []v1alpha1.PlanUsage{read(0.2, 0.3, r), read(0.01, 0.03, next)}, 0.02, 0.03, next},
		{"a late run from the old window", []v1alpha1.PlanUsage{read(0.01, 0.03, next), read(0.2, 0.3, r)}, 0.02, 0.03, next},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			unpinned(e)
			a, _ := e.register("gus", "mbp", &v1alpha1.Lending{Unlimited: true}, codexOffer, claudeOffer)
			for i, p := range tt.runs {
				id := fmt.Sprintf("tsk_%d", i+1)
				e.task(id, "implement", nil)
				g := e.mustLease(a, id)
				if _, err := e.s.Complete(e.ctx, a, g.Lease.ID, v1alpha1.Result{
					Status: v1alpha1.ResultDone, Harness: &v1alpha1.ResultHarness{PlanUsage: []v1alpha1.PlanUsage{p}},
				}); err != nil {
					t.Fatal(err)
				}
			}
			p := e.getAgent(a).Status.Harnesses["codex"].PlanShare
			if p == nil || math.Abs(p.Share-tt.share) > 1e-9 || math.Abs(p.Highest-tt.high) > 1e-9 || !p.ResetsAt.Equal(tt.reset) {
				t.Fatalf("plan share = %+v, want share %v highest %v until %v", p, tt.share, tt.high, tt.reset)
			}
		})
	}
}
