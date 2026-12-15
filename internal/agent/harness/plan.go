package harness

import (
	"log/slog"
	"sync"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
)

// PlanWindowOf maps a plan window's length to its PlanWindow: 300 minutes is five_hour, 10080
// seven_day; any other length is none (false).
func PlanWindowOf(minutes int64) (v1alpha1.PlanWindow, bool) {
	switch minutes {
	case 300:
		return v1alpha1.PlanFiveHour, true
	case 10080:
		return v1alpha1.PlanSevenDay, true
	}
	return "", false
}

// PlanTracker keeps each plan window's first and last reading of one run, in the order the
// windows were first seen. A reading whose window resets at another time (the window rolled
// over) starts the window again. It is safe for concurrent use; the zero value is ready.
type PlanTracker struct {
	mu      sync.Mutex
	windows []planWindow
}

type planWindow struct {
	first, last PlanReading
	readings    int
}

// Add records a reading.
func (t *PlanTracker) Add(r PlanReading) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range t.windows {
		w := &t.windows[i]
		if w.first.Window != r.Window {
			continue
		}
		if !w.last.ResetsAt.Equal(r.ResetsAt) {
			*w = planWindow{first: r, last: r, readings: 1}
			return
		}
		w.last = r
		w.readings++
		return
	}
	t.windows = append(t.windows, planWindow{first: r, last: r, readings: 1})
}

// Usage is the run's planUsage: each window with at least two readings (one says nothing of
// what the run used; logged at debug).
func (t *PlanTracker) Usage(log *slog.Logger) []v1alpha1.PlanUsage {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []v1alpha1.PlanUsage
	for _, w := range t.windows {
		if w.readings < 2 {
			if log != nil {
				log.Debug("a plan window with one reading adds nothing", "window", w.first.Window)
			}
			continue
		}
		out = append(out, v1alpha1.PlanUsage{
			Window: w.first.Window, First: w.first.Utilization, Last: w.last.Utilization, ResetsAt: w.last.ResetsAt.UTC(),
		})
	}
	return out
}

// MergePlanUsage adds over's windows to base, replacing a window base has too.
func MergePlanUsage(base, over []v1alpha1.PlanUsage) []v1alpha1.PlanUsage {
	out := make([]v1alpha1.PlanUsage, 0, len(base)+len(over))
	for _, b := range base {
		replaced := false
		for _, o := range over {
			replaced = replaced || o.Window == b.Window
		}
		if !replaced {
			out = append(out, b)
		}
	}
	out = append(out, over...)
	if len(out) == 0 {
		return nil
	}
	return out
}
