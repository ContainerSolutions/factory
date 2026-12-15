package pipeline

import (
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/ContainerSolutions/factory/internal/agent/harness"
	"github.com/ContainerSolutions/factory/internal/agent/runner"
	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
)

type nopSink struct{}

func (nopSink) Progress(v1alpha1.ProgressEvent) {}
func (nopSink) Usage(runner.UsageDelta)         {}

// The monitor keeps each plan window's first and last reading (a window with one reading
// is left out), and a subscription run's estimated cost apart from its cost.
func TestMonitorPlanUsageAndEstimate(t *testing.T) {
	r1 := time.Date(2026, 10, 20, 8, 0, 0, 0, time.UTC)
	r2 := r1.Add(7 * 24 * time.Hour)
	reading := func(w v1alpha1.PlanWindow, u float64, at time.Time) harness.PlanReading {
		return harness.PlanReading{Window: w, Utilization: u, ResetsAt: at}
	}
	tests := []struct {
		name     string
		readings []harness.PlanReading
		usage    []harness.UsageDelta
		want     []v1alpha1.PlanUsage
		cost     *float64
		estimate *float64
	}{
		{"no readings", nil, nil, nil, nil, nil},
		{"one reading", []harness.PlanReading{reading(v1alpha1.PlanSevenDay, 0.2, r1)}, nil, nil, nil, nil},
		{"first and last", []harness.PlanReading{
			reading(v1alpha1.PlanSevenDay, 0.2, r1), reading(v1alpha1.PlanFiveHour, 0.5, r1),
			reading(v1alpha1.PlanSevenDay, 0.22, r1), reading(v1alpha1.PlanSevenDay, 0.25, r1),
		}, nil, []v1alpha1.PlanUsage{{Window: v1alpha1.PlanSevenDay, First: 0.2, Last: 0.25, ResetsAt: r1}}, nil, nil},
		{"the window rolled over", []harness.PlanReading{
			reading(v1alpha1.PlanSevenDay, 0.9, r1), reading(v1alpha1.PlanSevenDay, 0.01, r2), reading(v1alpha1.PlanSevenDay, 0.02, r2),
		}, nil, []v1alpha1.PlanUsage{{Window: v1alpha1.PlanSevenDay, First: 0.01, Last: 0.02, ResetsAt: r2}}, nil, nil},
		{"an estimate", nil, []harness.UsageDelta{{InputTokens: 1}, {EstimatedCostUSD: f64(0.5)}}, nil, nil, f64(0.5)},
		{"a cost wins over an estimate", nil, []harness.UsageDelta{{CostUSD: f64(0.25)}, {EstimatedCostUSD: f64(0.5)}}, nil, f64(0.25), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &monitor{sink: nopSink{}}
			for _, r := range tt.readings {
				m.PlanUsage(r)
			}
			for _, u := range tt.usage {
				m.Usage(u)
			}
			if got := m.plan.Usage(slog.New(slog.DiscardHandler)); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("planUsage = %+v, want %+v", got, tt.want)
			}
			u := m.totals(0)
			if !reflect.DeepEqual(u.CostUSD, tt.cost) || !reflect.DeepEqual(u.EstimatedCostUSD, tt.estimate) {
				t.Errorf("cost %v, estimate %v; want %v, %v", u.CostUSD, u.EstimatedCostUSD, tt.cost, tt.estimate)
			}
		})
	}
}

func f64(v float64) *float64 { return &v }
