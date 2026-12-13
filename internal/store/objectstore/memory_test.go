package objectstore

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/store"
	"github.com/ContainerSolutions/factory/internal/store/journal"
	"github.com/ContainerSolutions/factory/internal/store/memory"
)

// The tests in this file keep the dispatcher's memory bounded, as the AWS kit's 1 GB instance
// needs (store.md §Object store, Memory): Event payloads and lock records never reach memory,
// compaction and loads stream, and the sweep keeps the state small.

// planted is state written straight to a bucket, as an older release left it.
type planted struct {
	t    *testing.T
	b    Bucket
	recs []memory.Record
	v    uint64
}

func plant(t *testing.T, b Bucket) *planted { return &planted{t: t, b: b} }

// object adds obj to the snapshot to come, at the next version.
func (p *planted) object(obj store.Object) {
	p.t.Helper()
	p.v++
	store.SetResourceVersion(obj, store.FormatVersion(p.v))
	store.SetCreatedAt(obj, epoch)
	data, err := json.Marshal(obj)
	must(p.t, err)
	p.recs = append(p.recs, memory.Record{
		Key: store.KeyOf(obj), Type: reflect.TypeOf(obj).Elem(), Data: data, Version: p.v, Created: epoch, Updated: epoch,
	})
}

// snapshot writes the snapshot of the objects added so far, at the current version, and
// returns its uncompressed size.
func (p *planted) snapshot() int {
	p.t.Helper()
	var plain bytes.Buffer
	must(p.t, journal.WriteSnapshot(&plain, p.recs, p.v, 1))
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, err := zw.Write(plain.Bytes())
	must(p.t, err)
	must(p.t, zw.Close())
	must(p.t, p.b.Create(p.t.Context(), snapshotName(p.v), gz.Bytes()))
	return plain.Len()
}

// entry writes the next log entry, by the dead writer ins_old.
func (p *planted) entry(op memory.Op, kind, name string, obj store.Object) {
	p.t.Helper()
	p.v++
	line := journal.Line{V: store.FormatVersion(p.v), At: epoch, Op: op, Kind: kind, Name: name, W: &journal.Writer{ID: "ins_old", Nonce: "n"}, Schema: 1}
	if obj != nil {
		store.SetResourceVersion(obj, store.FormatVersion(p.v))
		store.SetCreatedAt(obj, epoch)
		data, err := json.Marshal(obj)
		must(p.t, err)
		line.Obj = data
	}
	data, err := json.Marshal(line)
	must(p.t, err)
	must(p.t, p.b.Create(p.t.Context(), logName(p.v), data))
}

// storeLock is an older release's lock record.
func storeLock(name string, expires time.Time) *StoreLock {
	return &StoreLock{
		TypeMeta: v1alpha1.TypeMeta{Kind: KindStoreLock},
		Metadata: v1alpha1.ObjectMeta{Name: name},
		Holder:   "ins_old", Token: "t", ExpiresAt: expires,
	}
}

// webhookEvent is an Event as the GitHub adapter makes it: a few facts, and the payload.
func webhookEvent(id string, payload int) *v1alpha1.Event {
	raw := fmt.Sprintf(`{"action":"opened","issue":{"body":%q}}`, strings.Repeat("x", payload))
	return &v1alpha1.Event{
		TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindEvent}, ID: id, Source: "github-public",
		Type: v1alpha1.EventIssueOpened, Time: epoch,
		Data: v1alpha1.EventData{
			Provider: "github-public", Repo: "compliance-framework/docs",
			Facts: map[string]any{"title": "Translate the intro"}, Raw: json.RawMessage(raw),
		},
	}
}

// heldInMemory checks that the store's memory holds no Event payload and no lock record.
func heldInMemory(t *testing.T, s *Store) (total int) {
	t.Helper()
	recs, _ := s.mem.Snapshot()
	for _, r := range recs {
		if r.Key.Kind == KindStoreLock {
			t.Fatalf("a lock record in memory: %s", r.Key)
		}
		if r.Key.Kind == v1alpha1.KindEvent && strings.Contains(string(r.Data), `"raw"`) {
			t.Fatalf("an Event payload in memory: %s", r.Key)
		}
		total += len(r.Data)
	}
	return total
}

// slogText is a text logger into w, at info.
func slogText(w io.Writer) *slog.Logger { return slog.New(slog.NewTextHandler(w, nil)) }

// allocated returns the bytes allocated while fn ran (TotalAlloc, which never goes down: a
// whole-snapshot buffer shows up in it whenever it is freed).
func allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestProdShapedState is the AWS kit's state when it went down (Dec 2026): a snapshot whose
// Events carry ~16 KB payloads, and tens of thousands of lock entries past it. It loads with
// no payload and no lock record in memory, compacts in one sweep with bounded extra memory,
// and the next load is small.
func TestProdShapedState(t *testing.T) {
	ctx := t.Context()
	opts, clk := testOpts()
	b := NewFakeBucket(clk)
	p := plant(t, b)
	const events, payload, lockEntries = 1500, 16 << 10, 20_000
	for i := range events {
		p.object(webhookEvent(fmt.Sprintf("gh-%d/0", i), payload))
	}
	for i := range 200 {
		p.object(newRun(fmt.Sprintf("run-%03d", i)))
	}
	p.object(storeLock(lockLeader, epoch.Add(time.Hour)))
	p.object(storeLock("wi/held", epoch.Add(time.Hour)))
	snapSize := p.snapshot()
	// The log: every work item lock taken and released (create, renew, delete), the leader's
	// renewals, and some webhooks.
	for i := 0; p.v < uint64(events+202+lockEntries); i++ {
		name := fmt.Sprintf("wi/%d", i)
		p.entry(memory.OpCreate, KindStoreLock, name, storeLock(name, epoch.Add(time.Minute)))
		p.entry(memory.OpUpdate, KindStoreLock, lockLeader, storeLock(lockLeader, epoch.Add(time.Hour)))
		p.entry(memory.OpDelete, KindStoreLock, name, nil)
		if i%50 == 0 {
			p.entry(memory.OpCreate, v1alpha1.KindEvent, fmt.Sprintf("gh-log-%d/0", i), webhookEvent(fmt.Sprintf("gh-log-%d/0", i), payload))
		}
	}
	tail := p.v

	s := mustOpen(t, b, opts, WithWriterID("ins_new"), withoutBackground())
	li := s.Loaded()
	if li.Version != tail || li.LogEntries < lockEntries || li.Objects[KindStoreLock] != 0 {
		t.Fatalf("loaded %+v, want version %d, every entry replayed and no lock record", li, tail)
	}
	held := heldInMemory(t, s)
	if held > snapSize/20 {
		t.Fatalf("memory holds %d bytes of objects, want a small part of the %d-byte snapshot", held, snapSize)
	}
	var ev v1alpha1.Event
	must(t, s.Get(ctx, store.Key{Kind: v1alpha1.KindEvent, Name: "gh-7/0"}, &ev))
	if ev.Data.Raw != nil || ev.Data.Facts["title"] != "Translate the intro" {
		t.Fatalf("event = %+v, want its facts without its payload", ev.Data)
	}
	// The dead instance's unexpired leader record holds nobody off.
	u, err := s.Lock(ctx, lockLeader, time.Minute)
	must(t, err)
	u.Unlock()

	// One sweep compacts: the log was far past CompactEvery. The extra memory is a part of the
	// old snapshot's size: most of it is the fake bucket listing its 20 000 log entries for the
	// maintenance; the compaction's own is TestCompactionMemory's.
	var res store.SweepResult
	alloc := allocated(func() {
		res, err = s.Sweep(ctx)
	})
	must(t, err)
	if st := s.Compaction(); st.LogEntriesPastSnapshot != 0 || st.Snapshot != tail || st.LastCompaction.IsZero() {
		t.Fatalf("compaction status after one sweep = %+v, want a snapshot at %d", st, tail)
	}
	if alloc > uint64(snapSize)/2 {
		t.Fatalf("the sweep allocated %d bytes, want under half the %d-byte snapshot", alloc, snapSize)
	}
	if len(res.Objects) != 0 {
		t.Fatalf("the sweep deleted %v, want nothing (nothing is past retention)", res.Objects)
	}

	// The next load is small: the new snapshot, no payload, no lock, nothing to replay.
	rc, err := b.Open(ctx, snapshotName(tail))
	must(t, err)
	zr, err := gzip.NewReader(rc)
	must(t, err)
	newSize, err := io.Copy(io.Discard, zr)
	must(t, err)
	_ = rc.Close()
	if newSize > int64(snapSize)/20 {
		t.Fatalf("the new snapshot is %d bytes, want a small part of the old %d", newSize, snapSize)
	}
	clk.Advance(time.Second)
	fresh := mustOpen(t, b, opts, WithWriterID("ins_next"), withoutBackground())
	if li := fresh.Loaded(); li.Snapshot != tail || li.LogEntries != 0 {
		t.Fatalf("the next load = %+v, want the new snapshot and nothing past it", li)
	}
	heldInMemory(t, fresh)
	sameRecords(t, fresh, s)
}

// lockLeader is the leader lock's name (controllers.LeaderLock, which this package can't
// import).
const lockLeader = "leader"

// TestCompactionMemory bounds the memory a compaction takes: it streams the snapshot through
// gzip to a temp file and uploads that, so it allocates a little per object, not the store's
// size. Encoding the whole snapshot in memory (what OOM-killed the AWS kit's dispatcher) fails
// it.
func TestCompactionMemory(t *testing.T) {
	ctx := t.Context()
	opts, _ := testOpts()
	b, err := NewFileBucket(filepath.Join(t.TempDir(), "bucket"))
	must(t, err)
	p := plant(t, b)
	const objects, size = 8000, 4 << 10
	for i := range objects {
		ev := webhookEvent(fmt.Sprintf("gh-%d/0", i), 0)
		ev.Data.Raw = nil
		ev.Data.Facts["body"] = strings.Repeat("y", size) // kept: facts are the event
		p.object(ev)
	}
	snapSize := p.snapshot()
	s := mustOpen(t, b, opts, WithWriterID("ins_a"), withoutBackground())
	must(t, s.Create(ctx, newRun("r-new")))

	alloc := allocated(func() { must(t, s.Compact(ctx)) })
	// The record list, the gzip and file buffers: about a sixth of this store. Buffering the
	// snapshot costs more than its whole size (the buffer grows to it, then the gzip copy).
	if alloc > uint64(snapSize)/4 {
		t.Fatalf("compacting a %d-byte store allocated %d bytes, want under a quarter of it", snapSize, alloc)
	}
	fresh := mustOpen(t, b, opts, WithWriterID("ins_b"), withoutBackground())
	sameRecords(t, fresh, s)
}

// TestSweepKeepsStateSmall: the sweep deletes what is past retention (Events, Runs with their
// transcripts, Effects, BudgetCounters and finished Tasks; work items and pending Tasks stay),
// compacts once the log is CompactEvery past the newest snapshot, and its maintenance deletes
// the log entries and snapshots past the segment retention.
func TestSweepKeepsStateSmall(t *testing.T) {
	ctx := t.Context()
	opts, clk := testOpts()
	opts.Retention = 24 * time.Hour
	b := NewFakeBucket(clk)
	s := mustOpen(t, b, opts, WithWriterID("ins_a"), withoutBackground(), WithCompactEvery(10))

	effect := &v1alpha1.Effect{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindEffect}, Metadata: v1alpha1.ObjectMeta{Name: "eff-1"}}
	done := &v1alpha1.Task{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindTask}, Metadata: v1alpha1.TaskMeta{ID: "t-done"},
		Status: &v1alpha1.TaskStatus{Phase: v1alpha1.TaskSucceeded}}
	pending := &v1alpha1.Task{TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindTask}, Metadata: v1alpha1.TaskMeta{ID: "t-pending"},
		Status: &v1alpha1.TaskStatus{Phase: v1alpha1.TaskPending}}
	for _, o := range []store.Object{webhookEvent("gh-1/0", 64), newRun("r1"), effect, newCounter("c1"), done, pending, newWorkItem("wi-1")} {
		must(t, s.Create(ctx, o))
	}
	must(t, s.PutTranscript(ctx, "r1", []byte("\x1f\x8btranscript")))

	clk.Advance(25 * time.Hour)
	res, err := s.Sweep(ctx)
	must(t, err)
	want := map[string]int{v1alpha1.KindEvent: 1, v1alpha1.KindRun: 1, v1alpha1.KindEffect: 1, v1alpha1.KindBudgetCounter: 1, v1alpha1.KindTask: 1}
	for kind, n := range want {
		if res.Objects[kind] != n {
			t.Errorf("swept %d %s, want %d (result %v)", res.Objects[kind], kind, n, res.Objects)
		}
	}
	if names := b.Names(transcriptPrefix); len(names) != 0 {
		t.Errorf("transcript blobs after the sweep: %v", names)
	}
	must(t, s.Get(ctx, store.Key{Kind: v1alpha1.KindWorkItem, Name: "wi-1"}, &v1alpha1.WorkItem{}))
	must(t, s.Get(ctx, store.Key{Kind: v1alpha1.KindTask, Name: "t-pending"}, &v1alpha1.Task{}))
	first := s.Compaction()
	if first.Snapshot == 0 || first.LogEntriesPastSnapshot != 0 {
		t.Fatalf("compaction status = %+v, want a snapshot at the tail (the log was past CompactEvery)", first)
	}

	// A week and a day on, with more written: the entries the newest snapshot covers and the
	// snapshots that aren't the newest two go.
	clk.Advance(8 * 24 * time.Hour)
	for i := range 12 {
		must(t, s.Create(ctx, newWorkItem(fmt.Sprintf("wi-%d", i+2))))
	}
	_, err = s.Sweep(ctx)
	must(t, err)
	st := s.Compaction()
	if st.Snapshot <= first.Snapshot || st.LogEntriesPastSnapshot != 0 {
		t.Fatalf("compaction status = %+v, want a newer snapshot than %d", st, first.Snapshot)
	}
	for _, name := range b.Names(logPrefix) {
		if v, _ := versionOf(name, logPrefix, logSuffix); v <= first.Snapshot {
			t.Errorf("log entry %s is covered and past the segment retention, but kept", name)
		}
	}
	fresh := mustOpen(t, b, opts, WithWriterID("ins_b"), withoutBackground())
	sameRecords(t, fresh, s)
}

// TestFarBehindCatchesUp: a store tens of thousands of entries past its snapshot (compaction
// failed for a week) compacts at its tail in one sweep, and its failures were loud before.
func TestFarBehindCatchesUp(t *testing.T) {
	ctx := t.Context()
	opts, clk := testOpts()
	var logs bytes.Buffer
	opts.Logger = slogText(&logs)
	b := NewFakeBucket(clk)
	p := plant(t, b)
	p.object(newWorkItem("wi-0"))
	p.snapshot()
	for i := range 30_000 {
		p.entry(memory.OpCreate, v1alpha1.KindRun, fmt.Sprintf("r-%05d", i), newRun(fmt.Sprintf("r-%05d", i)))
	}
	s := mustOpen(t, b, opts, WithWriterID("ins_a"), withoutBackground())

	// The bucket refuses snapshots: the sweep says so at error, with how far behind it is.
	b.SetFaults(func(r FakeRequest) Fault {
		if r.Op == FakeCreate && strings.HasPrefix(r.Name, snapshotPrefix) {
			return Fail
		}
		return Pass
	})
	_, err := s.Sweep(ctx)
	if err == nil || !strings.Contains(err.Error(), "compaction") {
		t.Fatalf("sweep with snapshots refused = %v, want a compaction error", err)
	}
	if out := logs.String(); !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "logEntriesPastSnapshot=30000") || !strings.Contains(out, "step=compaction") {
		t.Fatalf("the failed compaction wasn't logged at error with the lag:\n%s", out)
	}
	if st := s.Compaction(); st.Failures == 0 || st.LogEntriesPastSnapshot != 30_000 {
		t.Fatalf("compaction status = %+v, want a failure counted and the lag", st)
	}

	b.SetFaults(nil)
	clk.Advance(time.Minute)
	_, err = s.Sweep(ctx)
	must(t, err)
	if st := s.Compaction(); st.LogEntriesPastSnapshot != 0 || st.Snapshot != p.v {
		t.Fatalf("after one good sweep: %+v, want a snapshot at %d", st, p.v)
	}
}

// TestLegacyLockEntries: lock records an older release wrote load as nothing, before and after
// the snapshot, and a lock entry a still-running older release appends is skipped by a sync
// (the version moves on, nothing changes) without stopping the store.
func TestLegacyLockEntries(t *testing.T) {
	ctx := t.Context()
	opts, _ := testOpts()
	b := NewFakeBucket(opts.Clock)
	p := plant(t, b)
	p.object(storeLock(lockLeader, epoch.Add(time.Hour)))
	p.object(newWorkItem("wi-1"))
	p.snapshot()
	p.entry(memory.OpUpdate, KindStoreLock, lockLeader, storeLock(lockLeader, epoch.Add(2*time.Hour)))
	p.entry(memory.OpCreate, KindStoreLock, "wi/wi-1", storeLock("wi/wi-1", epoch.Add(time.Hour)))

	s := mustOpen(t, b, opts, WithWriterID("ins_new"), withoutBackground())
	heldInMemory(t, s)
	var locks []*StoreLock
	_, err := s.List(ctx, KindStoreLock, store.ListOptions{}, &locks)
	must(t, err)
	if len(locks) != 0 {
		t.Fatalf("lock records: %v", locks)
	}
	p.entry(memory.OpDelete, KindStoreLock, "wi/wi-1", nil) // the older release, still running
	must(t, s.Sync(ctx))
	if s.mem.Version() != p.v {
		t.Fatalf("version after the sync = %d, want %d", s.mem.Version(), p.v)
	}
	must(t, s.Create(ctx, newWorkItem("wi-2")))
	u, err := s.Lock(ctx, "wi/wi-1", time.Minute)
	must(t, err)
	u.Unlock()
}
