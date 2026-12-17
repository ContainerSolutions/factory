package store

import (
	"context"
	"log/slog"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
)

// Retention says how an object ages out.
type Retention int

// Retention rules (LLD store.md §Retention).
const (
	// Keep: never swept (WorkItem, Agent, Approval, internal kinds unless they say otherwise).
	Keep Retention = iota
	// SinceCreated: swept Options.Retention after creation (Run, Event, Effect, BudgetCounter;
	// transcripts likewise).
	SinceCreated
	// SinceUpdated: swept Options.Retention after its last write (a Task in a terminal phase,
	// Succeeded, Failed or Cancelled: its last write is when it got there).
	SinceUpdated
)

// Retained is an object that says its own retention: an internal kind the store doesn't know,
// such as the rule controller's processed mark of an Event, which goes with its event.
type Retained interface {
	Retention() Retention
}

// RetentionOf returns obj's retention rule. It depends on obj's state (a Task's phase), so a
// store evaluates it on every write.
func RetentionOf(obj Object) Retention {
	if r, ok := obj.(Retained); ok {
		return r.Retention()
	}
	switch o := obj.(type) {
	case *v1alpha1.Run, *v1alpha1.Event, *v1alpha1.Effect, *v1alpha1.BudgetCounter:
		return SinceCreated
	case *v1alpha1.Task:
		if o.Status != nil {
			switch o.Status.Phase {
			case v1alpha1.TaskSucceeded, v1alpha1.TaskFailed, v1alpha1.TaskCancelled:
				return SinceUpdated
			}
		}
	}
	return Keep
}

// Expired reports whether an object under rule r, created and last written at the given
// times, is past retention at now.
func Expired(r Retention, created, updated, now time.Time, retention time.Duration) bool {
	switch r {
	case SinceCreated:
		return !now.Before(created.Add(retention))
	case SinceUpdated:
		return !now.Before(updated.Add(retention))
	}
	return false
}

// RunSweeper calls s.Sweep at once and then every interval (DefaultSweepInterval when 0) until
// ctx ends. The first sweep doesn't wait: a dispatcher restarted before an interval passed
// (one crash-looping, or a leader that just took over) still sweeps and compacts. Errors are
// logged at error, not returned: the next tick tries again.
func RunSweeper(ctx context.Context, s Sweeper, interval time.Duration, log *slog.Logger) {
	if interval <= 0 {
		interval = DefaultSweepInterval
	}
	if log == nil {
		log = slog.Default()
	}
	sweep := func() {
		if _, err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
			log.ErrorContext(ctx, "store: sweep failed", "err", err)
		}
	}
	sweep()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			sweep()
		}
	}
}

// CompactionReporter is a store that keeps a log above its snapshots and compacts it (the
// object store). /metrics reports it, so an alarm can watch compaction keep the state small.
type CompactionReporter interface {
	Compaction() CompactionStatus
}

// CompactionStatus is a CompactionReporter's state.
type CompactionStatus struct {
	// LogEntriesPastSnapshot is how many log entries are past the newest snapshot: what every
	// start replays. It grows when compaction fails.
	LogEntriesPastSnapshot uint64
	// Snapshot is the newest snapshot's version (0 when there is none).
	Snapshot uint64
	// LastCompaction is when the newest snapshot was written (zero when there is none).
	LastCompaction time.Time
	// Failures counts the compactions and maintenance runs that failed in this process.
	Failures uint64
}
