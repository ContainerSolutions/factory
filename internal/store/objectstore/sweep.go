package objectstore

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/ContainerSolutions/factory/internal/store"
	"github.com/ContainerSolutions/factory/internal/store/journal"
)

// errStop ends a listing early.
var errStop = errors.New("stop")

// Sweep implements store.Sweeper. It deletes, through the log, the objects past retention
// (store.RetentionOf), as memory's sweep does, and the transcript blobs whose putAt is past
// retention, with their records.
//
// Then it compacts when the log is CompactEvery entries past the newest snapshot, and at its
// first run and once a day after it deletes the log entries and snapshots past the segment
// retention, the orphan transcript blobs and the old lock generations. A failure of either is
// logged at error, saying which step failed and how far the log is past the snapshot, counted
// for /metrics (Compaction), and returned. The leader runs it (store.RunSweeper).
func (s *Store) Sweep(ctx context.Context) (store.SweepResult, error) {
	res := store.SweepResult{Objects: map[string]int{}}
	if err := ctx.Err(); err != nil {
		return res, store.Errorf("sweep", store.Key{}, err, "")
	}
	err := s.write(ctx, "sweep", store.Key{}, func(ctx context.Context) error {
		r, err := s.mem.Sweep(ctx)
		for k, n := range r.Objects {
			res.Objects[k] += n
		}
		return err
	})
	if err != nil {
		return res, err
	}
	now := s.clk.Now()
	if res.Transcripts, err = s.sweepTranscripts(ctx, now); err != nil {
		return res, store.Errorf("sweep", store.Key{Kind: KindTranscriptBlob}, err, "")
	}
	if res.Transcripts > 0 {
		s.log.InfoContext(ctx, "store: swept transcripts", "transcripts", res.Transcripts, "retention", s.opts.Retention.String())
	}
	// What follows only saves space: a failure is returned (the next sweep tries again), with
	// the result of what was swept.
	var errs []error
	if err := s.maybeCompact(ctx); err != nil {
		errs = append(errs, s.failed(ctx, "compaction", err))
	}
	s.mu.Lock()
	due := now.Sub(s.lastMaint) >= maintenanceEvery
	if due {
		s.lastMaint = now
	}
	s.mu.Unlock()
	if due {
		if err := s.maintain(ctx, now); err != nil {
			errs = append(errs, s.failed(ctx, "log retention, orphan scan and lock cleanup", err))
			s.mu.Lock()
			s.lastMaint = time.Time{} // try again at the next sweep
			s.mu.Unlock()
		}
	}
	if err := errors.Join(errs...); err != nil {
		return res, store.Errorf("sweep", store.Key{}, err, "")
	}
	return res, nil
}

// failed logs a failed compaction or maintenance step at error, with how far the log is past
// the newest snapshot (what every start replays), counts it, and returns err naming the step.
func (s *Store) failed(ctx context.Context, step string, err error) error {
	st := s.Compaction()
	s.mu.Lock()
	s.compactFailures++
	s.mu.Unlock()
	if ctx.Err() == nil {
		s.log.ErrorContext(ctx, "store: "+step+" failed; the log keeps growing until it works",
			"step", step, "err", err, "logEntriesPastSnapshot", st.LogEntriesPastSnapshot,
			"snapshot", st.Snapshot, "compactEvery", s.cfg.compactEvery)
	}
	return fmt.Errorf("%s (the log is %d entries past snapshot %d): %w", step, st.LogEntriesPastSnapshot, st.Snapshot, err)
}

// maybeCompact compacts when the log is CompactEvery entries past the newest snapshot this
// store knows of. A store far behind compacts at its current version in one go.
func (s *Store) maybeCompact(ctx context.Context) error {
	s.mu.Lock()
	snapV := s.snapV
	s.mu.Unlock()
	if s.mem.Version() < snapV+s.cfg.compactEvery {
		return nil
	}
	return s.compact(ctx)
}

// compact writes snapshots/<V>.json.gz from memory at version V, create-only: a snapshot is
// never overwritten, and another dispatcher's compaction at the same version is as good.
//
// It streams: the records are memory's own (shared, not copied), each object's JSON goes
// through gzip to a temp file (the file bucket's tmp dir, or the system's), and the file is
// uploaded from disk. The extra memory is the record list and the encoders' buffers, never
// the snapshot's size (TestCompactionMemory): buffering it whole is what OOM-killed the AWS
// kit's dispatcher once its state passed 100 MB.
func (s *Store) compact(ctx context.Context) error {
	recs, v := s.mem.Snapshot()
	s.mu.Lock()
	snapV, schema := s.snapV, max(s.cfg.schema, s.maxSchema)
	s.mu.Unlock()
	if v == 0 || v <= snapV {
		return nil
	}
	slices.SortFunc(recs, journal.CompareRecords) // ours: WriteSnapshot needn't copy them
	name := snapshotName(v)
	f, err := os.CreateTemp(s.tempDir(), "snapshot-*.json.gz")
	if err != nil {
		return fmt.Errorf("create a temp file for %s: %w", name, err)
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()
	zw := gzip.NewWriter(f)
	if err := journal.WriteSnapshot(zw, recs, v, schema); err != nil {
		return fmt.Errorf("write %s to %s: %w", name, f.Name(), err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("compress %s to %s: %w", name, f.Name(), err)
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return fmt.Errorf("size of %s: %w", f.Name(), err)
	}
	rctx, cancel := context.WithTimeout(ctx, s.transferTimeout())
	err = s.b.CreateFrom(rctx, name, f, size)
	cancel()
	if err != nil && !errors.Is(err, ErrExists) {
		return fmt.Errorf("create %s: %w", name, err)
	}
	now := s.clk.Now()
	s.mu.Lock()
	if v > s.snapV {
		s.snapV, s.lastCompaction = v, now
	}
	s.mu.Unlock()
	s.log.Info("store: compacted", "snapshot", name, "objects", len(recs), "bytes", size)
	return nil
}

// tempDir is where a compaction writes the snapshot before it uploads it: the bucket's own
// tmp dir when it has one (a file:// bucket: same disk, never a tmpfs), else the system's.
func (s *Store) tempDir() string {
	if t, ok := s.b.(interface{ TempDir() string }); ok {
		return t.TempDir()
	}
	return os.TempDir()
}

// removeStaleTemp deletes the temp files a process killed mid-compaction or mid-upload left
// in the bucket's own tmp dir (a file:// bucket's .tmp/, which shares the state's disk), at
// Open: before the load and the first sweep, so a crash loop that dies in every compaction
// doesn't pile them up. Only files older than twice the transfer timeout go: a live writer's
// (another dispatcher on the bucket) is being written or uploaded within it. Their ages are
// measured against the store's clock, like the maintenance's. The system temp dir, which
// other programs share, is left alone. A failure is logged at warn, never fatal.
func (s *Store) removeStaleTemp(ctx context.Context) {
	t, ok := s.b.(interface {
		RemoveStaleTemp(cutoff time.Time) (int, error)
	})
	if !ok {
		return
	}
	olderThan := 2 * s.transferTimeout()
	n, err := t.RemoveStaleTemp(s.clk.Now().Add(-olderThan))
	if n > 0 {
		s.log.InfoContext(ctx, "store: removed temp files a killed compaction or upload left", "files", n, "olderThan", olderThan.String())
	}
	if err != nil {
		s.log.WarnContext(ctx, "store: removing stale temp files failed", "err", err)
	}
}

// maintain deletes what no load needs any more, without ever letting a lagging writer
// re-create a deleted entry (with MaxLag, which makes a writer reload when it hasn't seen the
// log for an hour):
//   - a log entry only when the newest snapshot covers it and it is older than the segment
//     retention;
//   - a snapshot only when it isn't one of the newest two and is older than the segment
//     retention;
//   - a transcript blob that has had no record for a day;
//   - a lock generation that isn't its lock's newest.
//
// Ages are the bucket's object times against the store's clock. There are no bucket lifecycle
// rules: an age-based rule could delete entries no snapshot covers yet.
func (s *Store) maintain(ctx context.Context, now time.Time) error {
	var snaps []ObjectInfo
	rctx, cancel := context.WithTimeout(ctx, 4*s.cfg.requestTimeout)
	err := s.b.List(rctx, snapshotPrefix, "", func(o ObjectInfo) error {
		if _, ok := versionOf(o.Name, snapshotPrefix, snapshotSuffix); ok {
			snaps = append(snaps, o)
		}
		return nil
	})
	cancel()
	if err != nil {
		return fmt.Errorf("list snapshots/: %w", err)
	}
	var errs []error
	snapshots, entries := 0, 0
	if len(snaps) > 0 {
		covered, _ := versionOf(snaps[len(snaps)-1].Name, snapshotPrefix, snapshotSuffix)
		s.mu.Lock()
		s.snapV = max(s.snapV, covered)
		s.mu.Unlock()
		for _, o := range snaps[:max(len(snaps)-2, 0)] {
			if now.Sub(o.Updated) < s.cfg.segmentRetention {
				continue
			}
			if err := s.deleteObject(ctx, o.Name); err != nil {
				errs = append(errs, err)
				continue
			}
			snapshots++
		}
		var old []string
		rctx, cancel := context.WithTimeout(ctx, s.transferTimeout())
		err := s.b.List(rctx, logPrefix, "", func(o ObjectInfo) error {
			v, ok := versionOf(o.Name, logPrefix, logSuffix)
			if !ok {
				return nil
			}
			if v > covered || now.Sub(o.Updated) < s.cfg.segmentRetention {
				return errStop // in version order: the rest is newer
			}
			old = append(old, o.Name)
			return nil
		})
		cancel()
		if err != nil && !errors.Is(err, errStop) {
			errs = append(errs, fmt.Errorf("list log/: %w", err))
		}
		for _, name := range old {
			if err := s.deleteObject(ctx, name); err != nil {
				errs = append(errs, err)
				break // keep the log contiguous from where it starts
			}
			entries++
		}
	}
	orphans, err := s.scanOrphans(ctx, now)
	if err != nil {
		errs = append(errs, err)
	}
	gens, err := s.sweepLockGens(ctx)
	if err != nil {
		errs = append(errs, err)
	}
	if snapshots+entries+orphans+gens > 0 {
		s.log.InfoContext(ctx, "store: deleted old log entries, snapshots, orphan transcripts and lock generations",
			"logEntries", entries, "snapshots", snapshots, "orphanTranscripts", orphans, "lockGenerations", gens,
			"segmentRetention", s.cfg.segmentRetention.String())
	}
	return errors.Join(errs...)
}

// deleteObject deletes one object; one already gone is fine.
func (s *Store) deleteObject(ctx context.Context, name string) error {
	rctx, cancel := s.requestCtx(ctx)
	defer cancel()
	if err := s.b.Delete(rctx, name); err != nil && !errors.Is(err, ErrNotExist) {
		return fmt.Errorf("delete %s: %w", name, err)
	}
	return nil
}

// Compact writes a snapshot of the store now, when the log has entries past the newest one
// this store knows of (the sweep does it every CompactEvery entries, and Close at the end).
func (s *Store) Compact(ctx context.Context) error {
	if err := s.compact(ctx); err != nil {
		return fmt.Errorf("objectstore: compact: %w", err)
	}
	return nil
}
