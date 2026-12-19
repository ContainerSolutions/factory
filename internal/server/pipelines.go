package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/apiserver/gen"
	"github.com/ContainerSolutions/factory/internal/catalog"
	"github.com/ContainerSolutions/factory/internal/server/summary"
	"github.com/ContainerSolutions/factory/internal/store"
)

// The Pipelines page's windows (PipelineWindow) and its events' bounds (getPipelineSummary's
// limit).
var pipelineWindows = map[string]time.Duration{"1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour}

const (
	defaultPipelineWindow = "24h"
	defaultPipelineEvents = 50
	maxPipelineEvents     = 200
)

// ListPipelineSummaries implements gen.StrictServerInterface: every RuleSet of the loaded catalog
// with its work items' totals (summary.Index.Count), from the store on every call.
func (s *Server) ListPipelineSummaries(ctx context.Context, req gen.ListPipelineSummariesRequestObject) (gen.ListPipelineSummariesResponseObject, error) {
	window, err := pipelineWindow((*string)(req.Params.Window))
	if err != nil {
		return nil, err
	}
	cat, err := s.catalog()
	if err != nil {
		return nil, err
	}
	defs := pipelineDefs(cat)
	x, now, err := s.pipelineIndex(ctx, pipelineWindows[window], defs, false)
	if err != nil {
		return nil, err
	}
	type item struct {
		RuleSet string `json:"ruleSet"`
		summary.Totals
	}
	items := []item{}
	for _, p := range defs {
		items = append(items, item{RuleSet: p.RuleSet, Totals: x.Count(p)})
	}
	out := gen.ListPipelineSummaries200JSONResponse{Sha: cat.SHA, Window: window, From: now.Add(-pipelineWindows[window]), To: now,
		RetentionSeconds: s.retentionSeconds()}
	if err := convert(items, &out.Items); err != nil {
		return nil, err
	}
	return out, nil
}

// GetPipelineSummary implements gen.StrictServerInterface: one pipeline's activity over the window
// (summary.Index.Summarize), with the events its decisions and tasks name read from the store.
func (s *Server) GetPipelineSummary(ctx context.Context, req gen.GetPipelineSummaryRequestObject) (gen.GetPipelineSummaryResponseObject, error) {
	window, err := pipelineWindow((*string)(req.Params.Window))
	if err != nil {
		return nil, err
	}
	limit := defaultPipelineEvents
	if l := req.Params.Limit; l != nil {
		if *l < 1 || *l > maxPipelineEvents {
			return nil, fieldError("limit", fmt.Sprintf("1 to %d", maxPipelineEvents))
		}
		limit = *l
	}
	cat, err := s.catalog()
	if err != nil {
		return nil, err
	}
	defs := pipelineDefs(cat)
	i := slices.IndexFunc(defs, func(p summary.Pipeline) bool { return p.RuleSet == req.RuleSet })
	if i < 0 {
		return nil, problemf(http.StatusNotFound, CodeNotFound, "no RuleSet %q in the catalog", req.RuleSet)
	}
	x, now, err := s.pipelineIndex(ctx, pipelineWindows[window], defs[i:i+1], true)
	if err != nil {
		return nil, err
	}
	sum := struct {
		RuleSet          string    `json:"ruleSet"`
		Sha              string    `json:"sha"`
		Window           string    `json:"window"`
		From             time.Time `json:"from"`
		To               time.Time `json:"to"`
		RetentionSeconds *int      `json:"retentionSeconds,omitempty"`
		summary.Summary
	}{req.RuleSet, cat.SHA, window, now.Add(-pipelineWindows[window]), now, s.retentionSeconds(), x.Summarize(defs[i], limit)}
	var out gen.PipelineSummary
	if err := convert(sum, &out); err != nil {
		return nil, err
	}
	return gen.GetPipelineSummary200JSONResponse(out), nil
}

// pipelineWindow checks a window parameter; none is the default.
func pipelineWindow(w *string) (string, error) {
	if w == nil {
		return defaultPipelineWindow, nil
	}
	if _, ok := pipelineWindows[*w]; !ok {
		return "", fieldError("window", "1h, 6h or 24h")
	}
	return *w, nil
}

// pipelineDefs are the catalog's RuleSets as summary pipelines, by name: each with the base
// RuleSets whose rules its pipeline draws (catalog.PipelineRule.From).
func pipelineDefs(cat *catalog.Catalog) []summary.Pipeline {
	var out []summary.Pipeline
	for _, p := range catalog.Pipelines(cat) {
		d := summary.Pipeline{RuleSet: p.RuleSet}
		for _, r := range p.Rules {
			if r.From != "" && !slices.Contains(d.Bases, r.From) {
				d.Bases = append(d.Bases, r.From)
			}
		}
		out = append(out, d)
	}
	return out
}

// pipelineScanTTL is how long one listing of the store serves the Pipelines page's requests once
// the store has changed: a refetch calls both endpoints, after every burst of updates, in every
// open tab. It is the page's debounce (1 s): a refetch an update set off comes at least that long
// after the update, so it never reads a listing from before it.
const pipelineScanTTL = time.Second

// maxScanEvents bounds the events pipelineScan keeps between listings; past it they are dropped.
const maxScanEvents = 10_000

// pipelineScan is what the Pipelines page reads of the store, shared by its requests: the work
// items and tasks, listed again only when the store has changed and at most once per
// pipelineScanTTL, and the runs and events looked up, by task and by id. An event never changes,
// and an ended run doesn't either (endRun ends a run once, its result with it), so those are kept
// across listings: a task's runs while the task is unchanged and all of them have ended. Its
// mutex is held while a request lists or looks up, so concurrent requests wait for one listing
// instead of each making their own.
type pipelineScan struct {
	mu      sync.Mutex
	at      time.Time
	version string // the store's when listed
	items   []v1alpha1.WorkItem
	tasks   []v1alpha1.Task
	runs    map[string]taskRuns        // by task
	events  map[string]*v1alpha1.Event // by id, without their raw payload; nil: not stored
}

// taskRuns are a task's runs, without their progress, read at the task's resourceVersion.
type taskRuns struct {
	version string
	runs    []v1alpha1.Run
}

// keep reports whether the runs still hold for t: t is unchanged and they have all ended.
func (r taskRuns) keep(t *v1alpha1.Task) bool {
	return r.version == t.Metadata.ResourceVersion && !slices.ContainsFunc(r.runs, func(run v1alpha1.Run) bool {
		return run.Status == nil || run.Status.End == ""
	})
}

// pipelineIndex is a summary index over the window ending now, for the pipelines defs: the
// shared scan's work items and tasks (relisted when older than pipelineScanTTL), the runs of the
// finished tasks the summaries read (summary.Index.RunTasks, listed by task, never every run),
// and with events, the events defs[0]'s summary names. Nothing is older than the store's
// retention.
func (s *Server) pipelineIndex(ctx context.Context, window time.Duration, defs []summary.Pipeline, events bool) (*summary.Index, time.Time, error) {
	sc := &s.pipelines
	sc.mu.Lock()
	defer sc.mu.Unlock()
	now := s.clk.Now().UTC()
	stale := sc.runs == nil || now.Sub(sc.at) >= pipelineScanTTL || now.Before(sc.at)
	if stale && sc.runs != nil {
		// Nothing changed since: keep it (a one-item page only reads the store's version).
		var one []v1alpha1.WorkItem
		meta, err := s.d.Store.List(ctx, v1alpha1.KindWorkItem, store.ListOptions{Limit: 1}, &one)
		if err != nil {
			return nil, time.Time{}, fmt.Errorf("list work items: %w", err)
		}
		stale = meta.ResourceVersion != sc.version
	}
	if stale {
		var items []v1alpha1.WorkItem
		var tasks []v1alpha1.Task
		meta, err := s.d.Store.List(ctx, v1alpha1.KindWorkItem, store.ListOptions{}, &items)
		if err != nil {
			return nil, time.Time{}, fmt.Errorf("list work items: %w", err)
		}
		if _, err := s.d.Store.List(ctx, v1alpha1.KindTask, store.ListOptions{}, &tasks); err != nil {
			return nil, time.Time{}, fmt.Errorf("list tasks: %w", err)
		}
		runs := map[string]taskRuns{}
		for i := range tasks {
			if r, ok := sc.runs[tasks[i].Metadata.ID]; ok && r.keep(&tasks[i]) {
				runs[tasks[i].Metadata.ID] = r
			}
		}
		if sc.events == nil || len(sc.events) > maxScanEvents {
			sc.events = map[string]*v1alpha1.Event{}
		}
		sc.at, sc.version, sc.items, sc.tasks, sc.runs = now, meta.ResourceVersion, items, tasks, runs
	}
	versions := make(map[string]string, len(sc.tasks))
	for _, t := range sc.tasks {
		versions[t.Metadata.ID] = t.Metadata.ResourceVersion
	}
	x := summary.NewIndex(summary.Input{Now: now, Window: window, Items: sc.items, Tasks: sc.tasks})
	var runs []v1alpha1.Run
	seen := map[string]bool{}
	for _, p := range defs {
		for _, task := range x.RunTasks(p) {
			if seen[task] {
				continue
			}
			seen[task] = true
			tr, ok := sc.runs[task]
			if !ok {
				var rs []v1alpha1.Run
				if _, err := s.d.Store.List(ctx, v1alpha1.KindRun, store.ListOptions{Field: map[string]string{store.FieldRunTask: task}}, &rs); err != nil {
					return nil, time.Time{}, fmt.Errorf("list runs of %s: %w", task, err)
				}
				for i := range rs {
					if rs[i].Status != nil {
						rs[i].Status.Progress = nil
					}
				}
				tr = taskRuns{version: versions[task], runs: rs}
				sc.runs[task] = tr
			}
			runs = append(runs, tr.runs...)
		}
	}
	x.AddRuns(runs)
	if events {
		var evs []v1alpha1.Event
		for _, id := range x.EventIDs(defs[0]) {
			ev, ok := sc.events[id]
			if !ok {
				ev = &v1alpha1.Event{}
				switch err := s.d.Store.Get(ctx, store.Key{Kind: v1alpha1.KindEvent, Name: id}, ev); {
				case errors.Is(err, store.ErrNotFound):
					ev = nil // aged out: summary.UnknownEvent
				case err != nil:
					return nil, time.Time{}, fmt.Errorf("get event %s: %w", id, err)
				default:
					ev.Data.Raw = nil
				}
				sc.events[id] = ev
			}
			if ev != nil {
				evs = append(evs, *ev)
			}
		}
		x.AddEvents(evs)
	}
	return x, now, nil
}

// retentionSeconds is Options.Retention, for the page's note; nil when unknown.
func (s *Server) retentionSeconds() *int {
	if s.opts.Retention <= 0 {
		return nil
	}
	r := int(s.opts.Retention / time.Second)
	return &r
}

// convert maps a summary to its API type: they share the JSON shape.
func convert(from, to any) error {
	b, err := json.Marshal(from)
	if err != nil {
		return fmt.Errorf("encode pipeline summary: %w", err)
	}
	if err := json.Unmarshal(b, to); err != nil {
		return fmt.Errorf("encode pipeline summary: %w", err)
	}
	return nil
}
