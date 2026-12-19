// Package summary computes a pipeline's activity for the Pipelines page (listPipelineSummaries,
// getPipelineSummary) from what the store holds: work items, their tasks and runs, and the
// events their decisions name. It is pure: the server lists the objects and passes the time.
//
// An item is on a pipeline when a rule of the pipeline's RuleSet fired on it, or a task's
// provenance names that RuleSet. A decision or task of a base RuleSet the pipeline borrows rules
// from (ccf-base's escalation, say) counts only for an item already on it: it doesn't put every
// item of the base on every pipeline that borrows it.
package summary

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
)

// Status values.
const (
	StatusActive = "active"
	StatusIdle   = "idle"
)

// UnknownEvent is the type of an event the store no longer holds (or never had).
const UnknownEvent = "event"

// NoOutcome counts a done task whose latest run gave no outcome.
const NoOutcome = "none"

// Input is what the store holds, and the window to look at: [Now-Window, Now]. Runs and events
// may be left out and added later (Index.AddRuns, Index.AddEvents): only those of the tasks
// Index.RunTasks names and the events Index.EventIDs names.
type Input struct {
	Now    time.Time
	Window time.Duration
	Items  []v1alpha1.WorkItem
	Tasks  []v1alpha1.Task
	Runs   []v1alpha1.Run
	Events []v1alpha1.Event
}

// Pipeline names a pipeline's RuleSet and the base RuleSets its rules come from.
type Pipeline struct {
	RuleSet string
	Bases   []string
}

// Totals is a pipeline's work items now and over the window.
type Totals struct {
	Status string `json:"status"`
	// Processing counts the items with a task of the pipeline in flight, now.
	Processing int `json:"processing"`
	// Processed counts the others that were closed, or whose latest task ended, in the window.
	Processed    int        `json:"processed"`
	LastActivity *time.Time `json:"lastActivity,omitempty"`
}

// Summary is one pipeline's activity over the window.
type Summary struct {
	Totals
	TaskSpecs  []TaskSpecCounts `json:"taskSpecs"`
	Firings    []Firing         `json:"firings"`
	Dispatches []Dispatch       `json:"dispatches"`
	Events     []Event          `json:"events"`
	MoreEvents int              `json:"moreEvents"`
}

// TaskSpecCounts counts each item's latest task of a TaskSpec by state.
type TaskSpecCounts struct {
	Name      string         `json:"name"`
	Queued    int            `json:"queued"`
	Running   int            `json:"running"`
	Done      int            `json:"done"`
	Failed    int            `json:"failed"`
	Cancelled int            `json:"cancelled"`
	Outcomes  map[string]int `json:"outcomes,omitempty"`
}

// Firing counts a rule's fired decisions on one event type (and, for a run's event, the TaskSpec
// that ran).
type Firing struct {
	RuleSet  string    `json:"ruleSet"`
	Rule     string    `json:"rule"`
	Event    string    `json:"event"`
	TaskSpec string    `json:"taskSpec,omitempty"`
	Fired    int       `json:"fired"`
	Last     time.Time `json:"last"`
}

// Dispatch counts the tasks a rule dispatched of one TaskSpec.
type Dispatch struct {
	RuleSet    string    `json:"ruleSet"`
	Rule       string    `json:"rule"`
	TaskSpec   string    `json:"taskSpec"`
	Dispatched int       `json:"dispatched"`
	Last       time.Time `json:"last"`
}

// Event is one event that touched the pipeline.
type Event struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	Time       time.Time `json:"time"`
	WorkItem   string    `json:"workItem"`
	Title      string    `json:"title"`
	TaskSpec   string    `json:"taskSpec,omitempty"`
	Fired      []RuleRef `json:"fired"`
	Dispatched []string  `json:"dispatched"`
}

// RuleRef is a rule, by its RuleSet.
type RuleRef struct {
	RuleSet string `json:"ruleSet"`
	Rule    string `json:"rule"`
}

// Index is Input arranged for lookups; build it once for every pipeline of a request.
type Index struct {
	in     Input
	from   time.Time
	tasks  map[string][]*v1alpha1.Task // by work item, oldest first
	ends   map[string]time.Time        // by task: its latest run's end
	latest map[string]*v1alpha1.Run    // by task: its highest attempt
	events map[string]eventInfo        // by id
	on     map[string][]onItem         // by pipeline: items' result
}

type eventInfo struct{ typ, spec string }

// NewIndex arranges in.
func NewIndex(in Input) *Index {
	x := &Index{in: in, from: in.Now.Add(-in.Window), tasks: map[string][]*v1alpha1.Task{},
		ends: map[string]time.Time{}, latest: map[string]*v1alpha1.Run{}, events: map[string]eventInfo{},
		on: map[string][]onItem{}}
	for i := range in.Tasks {
		t := &in.Tasks[i]
		x.tasks[t.Metadata.WorkItem] = append(x.tasks[t.Metadata.WorkItem], t)
	}
	for _, ts := range x.tasks {
		slices.SortFunc(ts, func(a, b *v1alpha1.Task) int {
			return cmp.Or(a.Metadata.CreatedAt.Compare(b.Metadata.CreatedAt), cmp.Compare(a.Metadata.ID, b.Metadata.ID))
		})
	}
	x.AddRuns(in.Runs)
	x.AddEvents(in.Events)
	return x
}

// AddRuns adds runs to look up (a task's end and its latest run's outcome): those of the tasks
// RunTasks names.
func (x *Index) AddRuns(runs []v1alpha1.Run) {
	for i := range runs {
		r := &runs[i]
		if r.Status != nil && r.Status.EndedAt.After(x.ends[r.Spec.Task]) {
			x.ends[r.Spec.Task] = r.Status.EndedAt
		}
		if l := x.latest[r.Spec.Task]; l == nil || r.Spec.Attempt > l.Spec.Attempt {
			x.latest[r.Spec.Task] = r
		}
	}
}

// RunTasks are the tasks whose runs Count and Summarize read for p, sorted: each item's latest
// task, and its latest task of each TaskSpec, once they are over. The server lists just their
// runs (a run carries its progress buffer: listing them all is the request's biggest cost).
func (x *Index) RunTasks(p Pipeline) []string {
	ids := map[string]bool{}
	for _, on := range x.items(p) {
		latest := map[string]*v1alpha1.Task{}
		for _, t := range on.tasks { // oldest first: the last one wins
			latest[t.Spec.TaskSpec.Name] = t
		}
		if n := len(on.tasks); n > 0 {
			latest[""] = on.tasks[n-1]
		}
		for _, t := range latest {
			if !inFlight(t) {
				ids[t.Metadata.ID] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(ids))
}

// AddEvents adds events to look up (their type, and a run's TaskSpec): those EventIDs names.
func (x *Index) AddEvents(events []v1alpha1.Event) {
	for _, e := range events {
		info := eventInfo{typ: string(e.Type)}
		if run, ok := e.Data.Facts["run"].(map[string]any); ok {
			info.spec, _ = run["spec"].(string)
		}
		x.events[e.ID] = info
	}
}

// EventIDs are the events Summarize names for p: those of its fired decisions and dispatched
// tasks in the window, sorted. The server gets just these from the store.
func (x *Index) EventIDs(p Pipeline) []string {
	ids := map[string]bool{}
	for _, on := range x.items(p) {
		for _, d := range on.decisions {
			if d.Event != "" && x.inWindow(d.At) {
				ids[d.Event] = true
			}
		}
		for _, t := range on.tasks {
			if e := t.Metadata.Provenance.Event; e != "" && x.inWindow(t.Metadata.CreatedAt) {
				ids[e] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(ids))
}

func inFlight(t *v1alpha1.Task) bool {
	switch phase(t) {
	case v1alpha1.TaskPending, v1alpha1.TaskLeased, v1alpha1.TaskRunning, v1alpha1.TaskCancelling:
		return true
	}
	return false
}

func phase(t *v1alpha1.Task) v1alpha1.TaskPhase {
	if t.Status == nil {
		return v1alpha1.TaskPending
	}
	return t.Status.Phase
}

// end is when a finished task ended: its latest run's end, else (it never ran) its creation.
func (x *Index) end(t *v1alpha1.Task) time.Time {
	if e, ok := x.ends[t.Metadata.ID]; ok {
		return e
	}
	return t.Metadata.CreatedAt
}

func (x *Index) inWindow(at time.Time) bool { return !at.Before(x.from) && !at.After(x.in.Now) }

// onItem is an item on the pipeline: its decisions and tasks of the pipeline's RuleSets.
type onItem struct {
	item      *v1alpha1.WorkItem
	decisions []*v1alpha1.Decision
	tasks     []*v1alpha1.Task
}

// items are the work items on p, each with what p's RuleSets did on it; worked out once per
// pipeline (Count, RunTasks, EventIDs and Summarize all read them).
func (x *Index) items(p Pipeline) []onItem {
	if on, ok := x.on[p.RuleSet]; ok {
		return on
	}
	sets := map[string]bool{p.RuleSet: true}
	for _, b := range p.Bases {
		sets[b] = true
	}
	var out []onItem
	for i := range x.in.Items {
		wi := &x.in.Items[i]
		on := onItem{item: wi}
		own := false
		if wi.Status != nil {
			for j := range wi.Status.Decisions {
				if d := &wi.Status.Decisions[j]; d.Fired && sets[d.RuleSet] {
					on.decisions = append(on.decisions, d)
					own = own || d.RuleSet == p.RuleSet
				}
			}
		}
		for _, t := range x.tasks[wi.Metadata.Name] {
			if pr := t.Metadata.Provenance; pr != nil && sets[pr.RuleSet] {
				on.tasks = append(on.tasks, t)
				own = own || pr.RuleSet == p.RuleSet
			}
		}
		if own {
			out = append(out, on)
		}
	}
	x.on[p.RuleSet] = out
	return out
}

// Count is p's totals.
func (x *Index) Count(p Pipeline) Totals {
	return x.count(x.items(p))
}

func (x *Index) count(items []onItem) Totals {
	t := Totals{Status: StatusIdle}
	var last time.Time
	for _, on := range items {
		for _, d := range on.decisions {
			last = later(last, d.At)
		}
		for _, task := range on.tasks {
			last = later(last, task.Metadata.CreatedAt)
		}
		switch {
		case slices.ContainsFunc(on.tasks, inFlight):
			t.Processing++
		case on.item.Status != nil && on.item.Status.Closed != nil && x.inWindow(on.item.Status.Closed.At),
			len(on.tasks) > 0 && x.inWindow(x.end(on.tasks[len(on.tasks)-1])):
			t.Processed++
		}
	}
	if t.Processing > 0 {
		t.Status = StatusActive
	}
	if !last.IsZero() {
		t.LastActivity = &last
	}
	return t
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// Summarize is p's activity over the window, with at most limit of its latest events (none when
// limit is not positive).
func (x *Index) Summarize(p Pipeline, limit int) Summary {
	items := x.items(p)
	s := Summary{Totals: x.count(items), TaskSpecs: x.taskSpecs(items), Firings: []Firing{}, Dispatches: []Dispatch{}}
	firings := map[Firing]*Firing{}
	dispatches := map[Dispatch]*Dispatch{}
	events := map[[2]string]*Event{}
	touch := func(on onItem, id string, at time.Time) *Event {
		k := [2]string{on.item.Metadata.Name, id}
		e := events[k]
		if e == nil {
			info, ok := x.events[id]
			if !ok {
				info.typ = UnknownEvent
			}
			e = &Event{ID: id, Type: info.typ, TaskSpec: info.spec, WorkItem: on.item.Metadata.Name,
				Title: title(on.item), Fired: []RuleRef{}, Dispatched: []string{}}
			events[k] = e
		}
		e.Time = later(e.Time, at)
		return e
	}
	for _, on := range items {
		// A debounced rule records two fired decisions for one event (on arrival, and when the
		// debounce runs its actions): it fired once.
		seen := map[RuleRef]map[string]bool{}
		for _, d := range on.decisions {
			if !x.inWindow(d.At) {
				continue
			}
			ref := RuleRef{RuleSet: d.RuleSet, Rule: d.Rule}
			if d.Event != "" {
				if seen[ref][d.Event] {
					continue
				}
				if seen[ref] == nil {
					seen[ref] = map[string]bool{}
				}
				seen[ref][d.Event] = true
			}
			k := Firing{RuleSet: d.RuleSet, Rule: d.Rule, Event: UnknownEvent}
			if d.Event != "" {
				e := touch(on, d.Event, d.At)
				e.Fired = append(e.Fired, RuleRef{RuleSet: d.RuleSet, Rule: d.Rule})
				k.Event, k.TaskSpec = e.Type, e.TaskSpec
			}
			f := firings[k]
			if f == nil {
				f = &k
				firings[k] = f
			}
			f.Fired++
			f.Last = later(f.Last, d.At)
		}
		for _, t := range on.tasks {
			at := t.Metadata.CreatedAt
			if !x.inWindow(at) {
				continue
			}
			pr := t.Metadata.Provenance
			if pr.Event != "" {
				e := touch(on, pr.Event, at)
				e.Dispatched = append(e.Dispatched, t.Spec.TaskSpec.Name)
			}
			k := Dispatch{RuleSet: pr.RuleSet, Rule: pr.Rule, TaskSpec: t.Spec.TaskSpec.Name}
			d := dispatches[k]
			if d == nil {
				d = &k
				dispatches[k] = d
			}
			d.Dispatched++
			d.Last = later(d.Last, at)
		}
	}
	for _, f := range firings {
		s.Firings = append(s.Firings, *f)
	}
	slices.SortFunc(s.Firings, func(a, b Firing) int {
		return cmp.Or(cmp.Compare(a.RuleSet, b.RuleSet), cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Event, b.Event), cmp.Compare(a.TaskSpec, b.TaskSpec))
	})
	for _, d := range dispatches {
		s.Dispatches = append(s.Dispatches, *d)
	}
	slices.SortFunc(s.Dispatches, func(a, b Dispatch) int {
		return cmp.Or(cmp.Compare(a.RuleSet, b.RuleSet), cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.TaskSpec, b.TaskSpec))
	})
	s.Events = make([]Event, 0, len(events))
	for _, e := range events {
		s.Events = append(s.Events, *e)
	}
	slices.SortFunc(s.Events, func(a, b Event) int {
		return cmp.Or(b.Time.Compare(a.Time), cmp.Compare(a.ID, b.ID), cmp.Compare(a.WorkItem, b.WorkItem))
	})
	limit = max(limit, 0)
	if len(s.Events) > limit {
		s.MoreEvents = len(s.Events) - limit
		s.Events = s.Events[:limit]
	}
	return s
}

// taskSpecs counts, per TaskSpec, each item's latest task of it: in flight now, or ended in the
// window.
func (x *Index) taskSpecs(items []onItem) []TaskSpecCounts {
	counts := map[string]*TaskSpecCounts{}
	for _, on := range items {
		latest := map[string]*v1alpha1.Task{}
		for _, t := range on.tasks { // oldest first: the last one wins
			latest[t.Spec.TaskSpec.Name] = t
		}
		for name, t := range latest {
			if !inFlight(t) && !x.inWindow(x.end(t)) {
				continue
			}
			c := counts[name]
			if c == nil {
				c = &TaskSpecCounts{Name: name}
				counts[name] = c
			}
			switch phase(t) {
			case v1alpha1.TaskPending:
				c.Queued++
			case v1alpha1.TaskLeased, v1alpha1.TaskRunning, v1alpha1.TaskCancelling:
				c.Running++
			case v1alpha1.TaskSucceeded:
				c.Done++
				if c.Outcomes == nil {
					c.Outcomes = map[string]int{}
				}
				c.Outcomes[x.outcome(t)]++
			case v1alpha1.TaskFailed:
				c.Failed++
			case v1alpha1.TaskCancelled:
				c.Cancelled++
			}
		}
	}
	out := make([]TaskSpecCounts, 0, len(counts))
	for _, c := range counts {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b TaskSpecCounts) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// outcome is a done task's latest run's outcome, NoOutcome when it gave none.
func (x *Index) outcome(t *v1alpha1.Task) string {
	if r := x.latest[t.Metadata.ID]; r != nil && r.Status != nil && r.Status.Result != nil && r.Status.Result.Outcome != "" {
		return r.Status.Result.Outcome
	}
	return NoOutcome
}

// title is an item's primary link's ref (else its first link's), else its name.
func title(wi *v1alpha1.WorkItem) string {
	links := wi.Spec.Links
	for _, l := range links {
		if l.Primary {
			return l.Ref
		}
	}
	if len(links) > 0 {
		return links[0].Ref
	}
	return wi.Metadata.Name
}
