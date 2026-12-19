package server

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/apiserver/gen"
	"github.com/ContainerSolutions/factory/internal/catalog"
	"github.com/ContainerSolutions/factory/internal/clock"
	"github.com/ContainerSolutions/factory/internal/store"
	"github.com/ContainerSolutions/factory/internal/store/memory"
)

// BenchmarkPipelineIndex is one Pipelines page refetch (listPipelineSummaries, then
// getPipelineSummary) over a busy day: 400 work items with 20 decisions each, 1,200 tasks and
// 1,200 runs, each run with a full 200-entry progress buffer, and their events. "first" starts
// from an empty scan every time; "cold" changes the store and lets the shared scan expire before
// every refetch (the ended runs of unchanged tasks and the events are kept); "unchanged" lets it expire
// with the store unchanged; "warm" refetches within it, as a burst does.
func BenchmarkPipelineIndex(b *testing.B) {
	cat, errs := catalog.LoadDir(os.DirFS(pocCatalog), catalog.Options{})
	if cat == nil || catalog.HasErrors(errs) {
		b.Fatalf("load PoC catalog: %v", errs)
	}
	clk := clock.NewFake(t0)
	st := memory.New(store.Options{Clock: clk, Logger: discardLogger()})
	seedBusyDay(b, st, clk)
	s := &Server{d: Deps{Store: st, Catalog: staticCatalog{cat}}, clk: clk, log: discardLogger()}
	ctx := context.Background()
	refetch := func() {
		if _, err := s.ListPipelineSummaries(ctx, gen.ListPipelineSummariesRequestObject{}); err != nil {
			b.Fatal(err)
		}
		if _, err := s.GetPipelineSummary(ctx, gen.GetPipelineSummaryRequestObject{RuleSet: "poc-docs-epic"}); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("first", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			s.pipelines.runs, s.pipelines.events = nil, nil
			refetch()
		}
	})
	b.Run("cold", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			clk.Advance(time.Minute)
			touch(b, st, "tsk_wi_0000_0")
			refetch()
		}
	})
	b.Run("unchanged", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			clk.Advance(time.Minute)
			refetch()
		}
	})
	b.Run("warm", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			refetch()
		}
	})
}

// touch updates task id, so the store's version moves on.
func touch(tb testing.TB, st store.Store, id string) {
	tb.Helper()
	ctx := context.Background()
	var t v1alpha1.Task
	if err := st.Get(ctx, store.Key{Kind: v1alpha1.KindTask, Name: id}, &t); err != nil {
		tb.Fatal(err)
	}
	t.Status.Attempts++
	if err := st.Update(ctx, &t); err != nil {
		tb.Fatal(err)
	}
}

func seedBusyDay(b *testing.B, st store.Store, clk *clock.Fake) {
	b.Helper()
	ctx := context.Background()
	create := func(o store.Object) {
		if err := st.Create(ctx, o); err != nil {
			b.Fatal(err)
		}
	}
	progress := make([]v1alpha1.ProgressEvent, 200)
	for i := range progress {
		progress[i] = v1alpha1.ProgressEvent{At: t0, Kind: "message", Message: strings.Repeat("progress ", 12)}
	}
	for i := range 400 {
		wi := fmt.Sprintf("wi_%04d", i)
		item := &v1alpha1.WorkItem{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindWorkItem},
			Metadata: v1alpha1.ObjectMeta{Name: wi},
			Spec:     v1alpha1.WorkItemSpec{Links: []v1alpha1.Link{{Provider: ghProvider, Ref: fmt.Sprintf("compliance-framework/docs#%d", i), Primary: true}}},
			Status:   &v1alpha1.WorkItemStatus{}}
		for d := range 20 {
			ev := fmt.Sprintf("ev-%s-%d", wi, d%3)
			item.Status.Decisions = append(item.Status.Decisions, v1alpha1.Decision{At: t0, Event: ev, RuleSet: "poc-docs-epic",
				Rule: "plan-epic", Fired: true, Inputs: map[string]any{"issue": strings.Repeat("x", 200)}})
		}
		create(item)
		for t := range 3 {
			id := fmt.Sprintf("tsk_%s_%d", wi, t)
			ev := fmt.Sprintf("ev-%s-%d", wi, t)
			create(&v1alpha1.Event{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindEvent}, ID: ev, Source: ghProvider,
				Type: "issue.opened", Time: t0, WorkItem: wi, Data: v1alpha1.EventData{Provider: ghProvider}})
			create(&v1alpha1.Task{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindTask},
				Metadata: v1alpha1.TaskMeta{ID: id, WorkItem: wi, Provenance: &v1alpha1.Provenance{Event: ev, RuleSet: "poc-docs-epic", Rule: "plan-epic"}},
				Spec:     v1alpha1.TaskRunSpec{TaskSpec: v1alpha1.TaskSpecRef{Name: fmt.Sprintf("spec-%d", t%2)}, Queue: "default"},
				Status:   &v1alpha1.TaskStatus{Phase: v1alpha1.TaskSucceeded}})
			create(&v1alpha1.Run{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindRun},
				Metadata: v1alpha1.ObjectMeta{Name: "run_" + id + "-1"},
				Spec:     v1alpha1.RunSpec{Task: id, Attempt: 1, Agent: "agt_x"},
				Status: &v1alpha1.RunStatus{StartedAt: t0, EndedAt: t0.Add(time.Minute), End: v1alpha1.RunCompleted, Progress: progress,
					Result: &v1alpha1.Result{Task: id, Status: v1alpha1.ResultDone, Outcome: "done"}}})
		}
	}
	clk.Advance(time.Hour)
}

// TestPipelineScanShared: requests within pipelineScanTTL share one listing of the store; a
// later one lists it again, unless the store hasn't changed since.
func TestPipelineScanShared(t *testing.T) {
	cat, errs := catalog.LoadDir(os.DirFS(pocCatalog), catalog.Options{})
	if cat == nil || catalog.HasErrors(errs) {
		t.Fatalf("load PoC catalog: %v", errs)
	}
	clk := clock.NewFake(t0)
	st := memory.New(store.Options{Clock: clk, Logger: discardLogger()})
	s := &Server{d: Deps{Store: st, Catalog: staticCatalog{cat}}, clk: clk, log: discardLogger()}
	ctx := context.Background()
	processing := func() int {
		t.Helper()
		r, err := s.GetPipelineSummary(ctx, gen.GetPipelineSummaryRequestObject{RuleSet: "poc-docs-epic"})
		if err != nil {
			t.Fatal(err)
		}
		return r.(gen.GetPipelineSummary200JSONResponse).Processing
	}
	if n := processing(); n != 0 {
		t.Fatalf("empty store: %d processing", n)
	}
	if err := st.Create(ctx, &v1alpha1.Task{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindTask},
		Metadata: v1alpha1.TaskMeta{ID: "tsk_1", WorkItem: "wi_1", Provenance: &v1alpha1.Provenance{Event: "ev-1", RuleSet: "poc-docs-epic", Rule: "plan-epic"}},
		Spec:     v1alpha1.TaskRunSpec{TaskSpec: v1alpha1.TaskSpecRef{Name: "plan-epic"}, Queue: "default"},
		Status:   &v1alpha1.TaskStatus{Phase: v1alpha1.TaskPending}}); err != nil {
		t.Fatal(err)
	}
	if err := st.Create(ctx, &v1alpha1.WorkItem{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindWorkItem}, Metadata: v1alpha1.ObjectMeta{Name: "wi_1"}}); err != nil {
		t.Fatal(err)
	}
	clk.Advance(pipelineScanTTL / 2)
	if n := processing(); n != 0 {
		t.Errorf("within the TTL: %d processing, want the shared scan's 0", n)
	}
	clk.Advance(pipelineScanTTL)
	if n := processing(); n != 1 {
		t.Errorf("after the TTL: %d processing, want 1", n)
	}
	listed := s.pipelines.at
	clk.Advance(time.Minute)
	if n := processing(); n != 1 || !s.pipelines.at.Equal(listed) {
		t.Errorf("store unchanged: %d processing, listed at %v, want 1 and the scan of %v", n, s.pipelines.at, listed)
	}
}

func TestTaskRunsKeep(t *testing.T) {
	ended := v1alpha1.Run{Status: &v1alpha1.RunStatus{End: v1alpha1.RunCompleted}}
	running := v1alpha1.Run{Status: &v1alpha1.RunStatus{}}
	task := &v1alpha1.Task{Metadata: v1alpha1.TaskMeta{ResourceVersion: "7"}}
	for _, tc := range []struct {
		name string
		r    taskRuns
		want bool
	}{
		{"unchanged, ended", taskRuns{version: "7", runs: []v1alpha1.Run{ended, ended}}, true},
		{"unchanged, no runs", taskRuns{version: "7"}, true},
		{"task changed", taskRuns{version: "6", runs: []v1alpha1.Run{ended}}, false},
		{"a run not ended", taskRuns{version: "7", runs: []v1alpha1.Run{ended, running}}, false},
		{"a run without status", taskRuns{version: "7", runs: []v1alpha1.Run{{}}}, false},
	} {
		if got := tc.r.keep(task); got != tc.want {
			t.Errorf("%s: keep = %v, want %v", tc.name, got, tc.want)
		}
	}
}
