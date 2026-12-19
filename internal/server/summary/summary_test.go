package summary

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var now = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

func ago(d time.Duration) time.Time { return now.Add(-d) }

// fixture builds the store objects of a few work items, in the shapes the dispatcher stores.
type fixture struct{ in Input }

func (f *fixture) item(name, ref string, closed time.Duration, ds ...v1alpha1.Decision) {
	wi := v1alpha1.WorkItem{
		Metadata: v1alpha1.ObjectMeta{Name: name, CreatedAt: ago(40 * time.Hour)},
		Spec:     v1alpha1.WorkItemSpec{Links: []v1alpha1.Link{{Provider: "github-public", Ref: ref, Kind: "pr", Primary: true}}},
		Status:   &v1alpha1.WorkItemStatus{Decisions: ds},
	}
	if closed > 0 {
		wi.Status.Closed = &v1alpha1.WorkItemClosed{Reason: v1alpha1.CloseDone, At: ago(closed)}
	}
	f.in.Items = append(f.in.Items, wi)
}

func fired(at time.Duration, event, ruleSet, rule string) v1alpha1.Decision {
	return v1alpha1.Decision{At: ago(at), Event: event, RuleSet: ruleSet, Rule: rule, Fired: true}
}

// task adds a task created at `created` ago and, unless phase is Pending, its run, which ended
// at `ended` ago (0: still running) with outcome.
func (f *fixture) task(id, item, spec string, created time.Duration, prov v1alpha1.Provenance, phase v1alpha1.TaskPhase, ended time.Duration, outcome string) {
	f.in.Tasks = append(f.in.Tasks, v1alpha1.Task{
		Metadata: v1alpha1.TaskMeta{ID: id, WorkItem: item, Provenance: &prov, CreatedAt: ago(created)},
		Spec:     v1alpha1.TaskRunSpec{TaskSpec: v1alpha1.TaskSpecRef{Name: spec}, Queue: "bumps"},
		Status:   &v1alpha1.TaskStatus{Phase: phase},
	})
	if phase == v1alpha1.TaskPending {
		return
	}
	r := v1alpha1.Run{
		Metadata: v1alpha1.ObjectMeta{Name: "run_" + id + "-1", CreatedAt: ago(created - time.Minute)},
		Spec:     v1alpha1.RunSpec{Task: id, Attempt: 1, Agent: "agt_gus-mac"},
		Status:   &v1alpha1.RunStatus{StartedAt: ago(created - time.Minute)},
	}
	if ended > 0 {
		r.Status.EndedAt = ago(ended)
		r.Status.End = v1alpha1.RunCompleted
		r.Status.Result = &v1alpha1.Result{Task: id, Status: v1alpha1.ResultDone, Outcome: outcome}
		if phase == v1alpha1.TaskFailed {
			r.Status.End, r.Status.Result = v1alpha1.RunFailed, nil
		}
	}
	f.in.Runs = append(f.in.Runs, r)
}

func (f *fixture) event(id, typ string, at time.Duration, runSpec string) {
	e := v1alpha1.Event{ID: id, Source: "github-public", Type: v1alpha1.EventType(typ), Time: ago(at),
		Data: v1alpha1.EventData{Provider: "github-public"}}
	if runSpec != "" {
		e.Source, e.Data.Provider = "factory", "factory"
		e.Data.Facts = map[string]any{"run": map[string]any{"spec": runSpec}}
	}
	f.in.Events = append(f.in.Events, e)
}

func prov(event, ruleSet, rule string) v1alpha1.Provenance {
	return v1alpha1.Provenance{Event: event, RuleSet: ruleSet, Rule: rule, CatalogSHA: "9f1e2d3"}
}

const (
	bumps = "ccf-bumps"
	base  = "ccf-base"
	impl  = "ccf-issue-impl"
	h     = time.Hour
	m     = time.Minute
)

var bumpsPipeline = Pipeline{RuleSet: bumps, Bases: []string{base}}

// bumpsFixture: on ccf-bumps (docs Renovate PRs), at 10:00:
//   - docs#412: its bump-fix failed (ccf-base escalated), then was redispatched and is running;
//   - docs#409: bump-fix fixed it, its review is queued;
//   - docs#405: bump-fix found no impact 5h ago;
//   - docs#401: review approved, merged and closed 30m ago;
//   - docs#390: its bump-fix ended 30h ago, outside the window;
//
// and off it: an issue on ccf-issue-impl, and an item only ccf-base acted on.
func bumpsFixture() Input {
	f := &fixture{in: Input{Now: now, Window: 24 * h}}
	// docs#412: pr.opened aged out of the store (retention): its type is unknown.
	f.event("gh/412-checks", "pr.checks.completed", 3*h, "")
	f.event("factory/run_t1-1/failed", "factory.run.failed", 2*h+20*m, "bump-fix")
	f.event("factory/cmd-redispatch-t1", "factory.command.redispatch", 40*m, "")
	f.item("wi_412", "compliance-framework/docs#412", 0,
		fired(3*h+30*m, "gh/412-opened", bumps, "record-bot-pr"),
		fired(3*h, "gh/412-checks", bumps, "fix-failing-bump"),
		fired(2*h+20*m, "factory/run_t1-1/failed", bumps, "record-bump"),
		fired(2*h+20*m, "factory/run_t1-1/failed", base, "escalate-needs-human"))
	f.task("t1", "wi_412", "bump-fix", 3*h, prov("gh/412-checks", bumps, "fix-failing-bump"), v1alpha1.TaskFailed, 2*h+20*m, "")
	f.task("t2", "wi_412", "bump-fix", 40*m, prov("factory/cmd-redispatch-t1", bumps, "fix-failing-bump"), v1alpha1.TaskRunning, 0, "")

	f.event("gh/409-checks", "pr.checks.completed", 2*h, "")
	f.event("factory/run_t3-1/completed", "factory.run.completed", 80*m, "bump-fix")
	f.item("wi_409", "compliance-framework/docs#409", 0,
		fired(2*h, "gh/409-checks", bumps, "fix-failing-bump"),
		fired(80*m, "factory/run_t3-1/completed", bumps, "record-bump"),
		fired(80*m, "factory/run_t3-1/completed", bumps, "review-bump-fix"))
	f.task("t3", "wi_409", "bump-fix", 2*h, prov("gh/409-checks", bumps, "fix-failing-bump"), v1alpha1.TaskSucceeded, 80*m, "fixed")
	f.task("t4", "wi_409", "review", 80*m, prov("factory/run_t3-1/completed", bumps, "review-bump-fix"), v1alpha1.TaskPending, 0, "")

	f.event("gh/405-checks", "pr.checks.completed", 6*h, "")
	f.event("factory/run_t5-1/completed", "factory.run.completed", 5*h, "bump-fix")
	f.item("wi_405", "compliance-framework/docs#405", 0,
		fired(6*h, "gh/405-checks", bumps, "fix-failing-bump"),
		fired(5*h, "factory/run_t5-1/completed", bumps, "report-no-impact"))
	f.task("t5", "wi_405", "bump-fix", 6*h, prov("gh/405-checks", bumps, "fix-failing-bump"), v1alpha1.TaskSucceeded, 5*h, "no-impact")

	f.event("gh/401-merged", "pr.merged", 30*m, "")
	f.item("wi_401", "compliance-framework/docs#401", 30*m,
		fired(30*m, "gh/401-merged", bumps, "close-merged-bump"))
	f.task("t6", "wi_401", "review", 3*h, prov("factory/run_t0-1/completed", bumps, "review-bump-fix"), v1alpha1.TaskSucceeded, 2*h, "approved")

	f.item("wi_390", "compliance-framework/docs#390", 0, fired(31*h, "gh/390-checks", bumps, "fix-failing-bump"))
	f.task("t7", "wi_390", "bump-fix", 31*h, prov("gh/390-checks", bumps, "fix-failing-bump"), v1alpha1.TaskSucceeded, 30*h, "fixed")

	f.item("wi_77", "compliance-framework/api#77", 0, fired(h, "gh/77-opened", impl, "plan-on-open"))
	f.task("t8", "wi_77", "plan-issue", h, prov("gh/77-opened", impl, "plan-on-open"), v1alpha1.TaskRunning, 0, "")
	f.item("wi_88", "compliance-framework/docs#88", 0, fired(h, "gh/88-labeled", base, "escalate-security"))
	return f.in
}

func TestCount(t *testing.T) {
	in := bumpsFixture()
	cases := []struct {
		name   string
		window time.Duration
		p      Pipeline
		want   Totals
	}{
		// #412 and #409 have a task in flight; #405 ended and #401 closed in the window; #390
		// ended before it; #77 and #88 aren't on ccf-bumps.
		{"bumps 24h", 24 * h, bumpsPipeline, Totals{Status: StatusActive, Processing: 2, Processed: 2}},
		// Only #401's close is in the last hour.
		{"bumps 1h", h, bumpsPipeline, Totals{Status: StatusActive, Processing: 2, Processed: 1}},
		// ccf-base's own pipeline: its escalations put #412 and #88 on it, but only ccf-base's
		// own tasks count there, and it dispatched none.
		{"base", 24 * h, Pipeline{RuleSet: base}, Totals{Status: StatusIdle}},
		{"issue-impl", 24 * h, Pipeline{RuleSet: impl, Bases: []string{base}}, Totals{Status: StatusActive, Processing: 1}},
		{"unknown RuleSet", 24 * h, Pipeline{RuleSet: "ccf-triage"}, Totals{Status: StatusIdle}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in.Window = tc.window
			got := NewIndex(in).Count(tc.p)
			got.LastActivity = nil
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCountBaseOnlyItem(t *testing.T) {
	// An item only ccf-base acted on is not on every pipeline that borrows ccf-base.
	in := Input{Now: now, Window: 24 * h}
	f := &fixture{in: in}
	f.item("wi_88", "compliance-framework/docs#88", 0, fired(h, "gh/88", base, "escalate-security"))
	f.task("t9", "wi_88", "bump-fix", h, prov("gh/88", base, "x"), v1alpha1.TaskRunning, 0, "")
	if got := NewIndex(f.in).Count(bumpsPipeline); got.Processing != 0 || got.LastActivity != nil {
		t.Errorf("a base-only item is on ccf-bumps: %+v", got)
	}
	if got := NewIndex(f.in).Count(Pipeline{RuleSet: base}); got.Processing != 1 {
		t.Errorf("ccf-base: %+v", got)
	}
}

func TestSummarizeTaskSpecs(t *testing.T) {
	in := bumpsFixture()
	cases := []struct {
		name   string
		window time.Duration
		want   map[string]TaskSpecCounts
	}{
		// #412's latest bump-fix is the redispatch, running: its failed first task doesn't count.
		{"24h", 24 * h, map[string]TaskSpecCounts{
			"bump-fix": {Name: "bump-fix", Running: 1, Done: 2, Outcomes: map[string]int{"fixed": 1, "no-impact": 1}},
			"review":   {Name: "review", Queued: 1, Done: 1, Outcomes: map[string]int{"approved": 1}},
		}},
		{"1h", h, map[string]TaskSpecCounts{
			"bump-fix": {Name: "bump-fix", Running: 1},
			"review":   {Name: "review", Queued: 1},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in.Window = tc.window
			got := NewIndex(in).Summarize(bumpsPipeline, 50).TaskSpecs
			if len(got) != len(tc.want) {
				t.Fatalf("got %+v", got)
			}
			for _, c := range got {
				w := tc.want[c.Name]
				if g, w := mustJSON(t, c), mustJSON(t, w); g != w {
					t.Errorf("%s: got %s, want %s", c.Name, g, w)
				}
			}
		})
	}
}

func TestEventIDs(t *testing.T) {
	in := bumpsFixture()
	in.Window = h
	want := []string{"factory/cmd-redispatch-t1", "gh/401-merged"}
	if got := NewIndex(in).EventIDs(bumpsPipeline); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// Added later, the events give the same summary as passed in Input.
	want1h := mustJSON(t, NewIndex(in).Summarize(bumpsPipeline, 50))
	all := in.Events
	in.Events = nil
	x := NewIndex(in)
	x.AddEvents(all)
	if got := mustJSON(t, x.Summarize(bumpsPipeline, 50)); got != want1h {
		t.Errorf("with AddEvents:\n%s\nwant\n%s", got, want1h)
	}
}

func TestRunTasks(t *testing.T) {
	in := bumpsFixture()
	// The latest task of each item and TaskSpec once over: not #412's failed first bump-fix
	// (redispatched), nor the running or queued ones.
	want := []string{"t3", "t5", "t6", "t7"}
	x := NewIndex(in)
	if got := x.RunTasks(bumpsPipeline); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// With only those runs, added later, the summary is the same.
	wantJSON := mustJSON(t, x.Summarize(bumpsPipeline, 50))
	var runs []v1alpha1.Run
	for _, r := range in.Runs {
		if slices.Contains(want, r.Spec.Task) {
			runs = append(runs, r)
		}
	}
	in.Runs = nil
	y := NewIndex(in)
	y.AddRuns(runs)
	if got := mustJSON(t, y.Summarize(bumpsPipeline, 50)); got != wantJSON {
		t.Errorf("with AddRuns:\n%s\nwant\n%s", got, wantJSON)
	}
}

func TestSummarizeEventsLimit(t *testing.T) {
	s := NewIndex(bumpsFixture()).Summarize(bumpsPipeline, 3)
	if len(s.Events) != 3 || s.MoreEvents != 7 {
		t.Fatalf("events %d, more %d", len(s.Events), s.MoreEvents)
	}
	// Latest first: #401's merge, then #412's redispatch, then #409's review dispatch.
	for i, id := range []string{"gh/401-merged", "factory/cmd-redispatch-t1", "factory/run_t3-1/completed"} {
		if s.Events[i].ID != id {
			t.Errorf("events[%d] = %s, want %s", i, s.Events[i].ID, id)
		}
	}
}

func TestSummarizeNoEvents(t *testing.T) {
	for _, limit := range []int{0, -1} {
		s := NewIndex(bumpsFixture()).Summarize(bumpsPipeline, limit)
		if len(s.Events) != 0 || s.MoreEvents != 10 {
			t.Errorf("limit %d: events %d, more %d", limit, len(s.Events), s.MoreEvents)
		}
	}
}

func TestSummarizeDebouncedOnce(t *testing.T) {
	// A debounced rule's two fired decisions for one event (on arrival, then debounce.go's
	// "debounced until") are one firing.
	f := &fixture{in: Input{Now: now, Window: 24 * h}}
	f.event("gh/420-checks", "pr.checks.completed", 2*h, "")
	f.item("wi_420", "compliance-framework/docs#420", 0,
		fired(2*h, "gh/420-checks", bumps, "fix-failing-bump"),
		fired(2*h-5*m, "gh/420-checks", bumps, "fix-failing-bump"))
	s := NewIndex(f.in).Summarize(bumpsPipeline, 50)
	if len(s.Firings) != 1 || s.Firings[0].Fired != 1 {
		t.Errorf("firings %+v", s.Firings)
	}
	if len(s.Events) != 1 || len(s.Events[0].Fired) != 1 {
		t.Errorf("events %+v", s.Events)
	}
}

// TestSummarizeGolden pins the whole 24h summary of ccf-bumps (go test -update rewrites it).
func TestSummarizeGolden(t *testing.T) {
	got, err := json.MarshalIndent(NewIndex(bumpsFixture()).Summarize(bumpsPipeline, 50), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "ccf-bumps.golden.json")
	if *update {
		if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(got)+"\n" {
		t.Errorf("summary differs from %s (go test -update):\n%s", path, got)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
