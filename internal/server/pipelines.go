package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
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
	x, now, err := s.pipelineIndex(ctx, pipelineWindows[window])
	if err != nil {
		return nil, err
	}
	type item struct {
		RuleSet string `json:"ruleSet"`
		summary.Totals
	}
	items := []item{}
	for _, p := range pipelineDefs(cat) {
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
	x, now, err := s.pipelineIndex(ctx, pipelineWindows[window])
	if err != nil {
		return nil, err
	}
	var events []v1alpha1.Event
	for _, id := range x.EventIDs(defs[i]) {
		var ev v1alpha1.Event
		switch err := s.d.Store.Get(ctx, store.Key{Kind: v1alpha1.KindEvent, Name: id}, &ev); {
		case errors.Is(err, store.ErrNotFound):
			continue // aged out: summary.UnknownEvent
		case err != nil:
			return nil, err
		}
		events = append(events, ev)
	}
	x.AddEvents(events)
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

// pipelineIndex lists the work items, tasks and runs the store holds (nothing older than its
// retention) into a summary index over the window ending now.
func (s *Server) pipelineIndex(ctx context.Context, window time.Duration) (*summary.Index, time.Time, error) {
	in := summary.Input{Now: s.clk.Now().UTC(), Window: window}
	if _, err := s.d.Store.List(ctx, v1alpha1.KindWorkItem, store.ListOptions{}, &in.Items); err != nil {
		return nil, time.Time{}, fmt.Errorf("list work items: %w", err)
	}
	if _, err := s.d.Store.List(ctx, v1alpha1.KindTask, store.ListOptions{}, &in.Tasks); err != nil {
		return nil, time.Time{}, fmt.Errorf("list tasks: %w", err)
	}
	if _, err := s.d.Store.List(ctx, v1alpha1.KindRun, store.ListOptions{}, &in.Runs); err != nil {
		return nil, time.Time{}, fmt.Errorf("list runs: %w", err)
	}
	return summary.NewIndex(in), in.Now, nil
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
