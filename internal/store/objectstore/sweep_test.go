package objectstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestSegmentRetention: the sweep deletes a log entry only once the newest snapshot covers it
// and it is older than the segment retention, and a snapshot only once it is neither one of
// the newest two nor younger than the retention. A fresh load still gets the whole state.
func TestSegmentRetention(t *testing.T) {
	r := newRig()
	s := r.open(t, "A")
	ctx := t.Context()
	day := 24 * time.Hour
	write := func(n int) {
		for range n {
			must(t, s.Create(ctx, newRun(fmt.Sprintf("r%02d", s.mem.Version()+1))))
		}
	}
	versions := func(prefix, suffix string) []uint64 {
		var out []uint64
		for _, n := range r.b.Names(prefix) {
			v, _ := versionOf(n, prefix, suffix)
			out = append(out, v)
		}
		return out
	}
	span := func(from, to uint64) []uint64 {
		var out []uint64
		for v := from; v <= to; v++ {
			out = append(out, v)
		}
		return out
	}
	write(6) // day 0: 1-6, snapshot 6
	must(t, s.Compact(ctx))
	r.clk.Advance(day)
	write(6) // day 1: 7-12, snapshot 12
	must(t, s.Compact(ctx))
	r.clk.Advance(day)
	write(6) // day 2: 13-18, snapshot 18, then 19-20 past it
	must(t, s.Compact(ctx))
	write(2)

	r.clk.Set(epoch.Add(7*day + time.Hour))
	_, err := s.Sweep(ctx)
	must(t, err)
	if got, want := versions(snapshotPrefix, snapshotSuffix), []uint64{12, 18}; !slices.Equal(got, want) {
		t.Fatalf("snapshots on day 7 = %v, want %v", got, want)
	}
	if got, want := versions(logPrefix, logSuffix), span(7, 20); !slices.Equal(got, want) {
		t.Fatalf("log on day 7 = %v, want %v (day 0's entries gone, the rest kept)", got, want)
	}

	r.clk.Set(epoch.Add(9*day + 2*time.Hour))
	_, err = s.Sweep(ctx)
	must(t, err)
	if got, want := versions(snapshotPrefix, snapshotSuffix), []uint64{12, 18}; !slices.Equal(got, want) {
		t.Fatalf("snapshots on day 9 = %v, want the newest two %v, however old", got, want)
	}
	if got, want := versions(logPrefix, logSuffix), []uint64{19, 20}; !slices.Equal(got, want) {
		t.Fatalf("log on day 9 = %v, want %v (what no snapshot covers stays)", got, want)
	}
	fresh := r.open(t, "fresh")
	sameRecords(t, fresh, s)
}

// TestOpenRemovesStaleTemp: a process killed mid-compaction or mid-upload leaves its
// snapshot-* and obj-* files in a file:// bucket's .tmp/; the next Open deletes those older
// than twice the transfer timeout, and leaves younger ones (a live writer's, another
// dispatcher's on the bucket) and files it didn't write. Ages are measured against the
// store's clock: once it moves past the threshold, the next Open deletes the formerly
// young files too.
func TestOpenRemovesStaleTemp(t *testing.T) {
	b, err := NewFileBucket(filepath.Join(t.TempDir(), "bucket"))
	must(t, err)
	tmp := b.TempDir()
	opts, clk := testOpts()
	now := clk.Now() // epoch, not the wall clock
	plant := func(name string, age time.Duration) {
		t.Helper()
		p := filepath.Join(tmp, name)
		must(t, os.WriteFile(p, []byte("partial"), 0o600))
		must(t, os.Chtimes(p, now.Add(-age), now.Add(-age)))
	}
	left := func() []string {
		t.Helper()
		var names []string
		ents, err := os.ReadDir(tmp)
		must(t, err)
		for _, e := range ents {
			names = append(names, e.Name())
		}
		return names
	}
	plant("snapshot-111.json.gz", time.Hour) // a killed compaction's
	plant("obj-222", time.Hour)              // a killed CreateFrom's
	plant("snapshot-333.json.gz", 0)         // a live compaction's
	plant("obj-444", 5*time.Minute)          // a live upload, within the transfer timeout
	plant("not-ours", 24*time.Hour)          // not a name the store writes
	s := mustOpen(t, b, opts, withoutBackground())

	if got, want := left(), []string{"not-ours", "obj-444", "snapshot-333.json.gz"}; !slices.Equal(got, want) {
		t.Fatalf(".tmp/ after Open = %v, want %v (only the stale snapshot-* and obj-* gone)", got, want)
	}

	// The store's clock, not the wall clock, sets the cutoff: past twice the transfer
	// timeout from the fresh file's time, the next Open deletes both formerly young files.
	later := 2*s.transferTimeout() + time.Minute
	clk.Advance(later)
	mustOpen(t, b, opts, withoutBackground())
	if got, want := left(), []string{"not-ours"}; !slices.Equal(got, want) {
		t.Fatalf(".tmp/ after Open with the store's clock %v later = %v, want %v (the young snapshot-* and obj-* gone once stale by the store's clock)", later, got, want)
	}
}

// TestSweepLockGenerations: the sweep's maintenance deletes every lock generation that isn't
// its lock's newest (a crash between a new generation and the old one's delete, or a failed
// delete, leaves them), for a plain lock directory and a base64url one (a name with '/'), and
// a lock held before the sweep is still held after it.
func TestSweepLockGenerations(t *testing.T) {
	r := newRig()
	var logs bytes.Buffer
	r.opts.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	a, b := r.open(t, "A"), r.open(t, "B")
	ctx := t.Context()

	// "leader": taken, released, taken again by A and held (generation 3).
	u, err := a.Lock(ctx, "leader", time.Minute)
	must(t, err)
	u.Unlock()
	held, err := a.Lock(ctx, "leader", time.Minute)
	must(t, err)
	// "wi/7": taken and released twice, by A then B (generation 4, released).
	for _, s := range []*Store{a, b} {
		u, err := s.Lock(ctx, "wi/7", time.Minute)
		must(t, err)
		u.Unlock()
	}
	leader, wi := lockDir("leader"), lockDir("wi/7")
	if !strings.HasPrefix(wi, lockPrefix+"~") {
		t.Fatalf("lockDir(wi/7) = %q, want a base64url directory", wi)
	}
	want := []string{lockGenName(leader, 3), lockGenName(wi, 4)}
	slices.Sort(want)
	if got := r.b.Names(lockPrefix); !slices.Equal(got, want) {
		t.Fatalf("generations before planting = %v, want %v", got, want)
	}
	// The older generations, as a crash or a failed delete leaves them.
	old := func(lock string) []byte {
		return []byte(`{"lock":"` + lock + `","holder":"ins_dead","token":"t","released":true}`)
	}
	for gen := uint64(1); gen < 3; gen++ {
		r.b.SetObject(lockGenName(leader, gen), old("leader"))
	}
	for gen := uint64(1); gen < 4; gen++ {
		r.b.SetObject(lockGenName(wi, gen), old("wi/7"))
	}

	_, err = a.Sweep(ctx) // the first sweep in a process runs the maintenance
	must(t, err)
	if got := r.b.Names(lockPrefix); !slices.Equal(got, want) {
		t.Fatalf("generations after the maintenance = %v, want only each lock's newest %v", got, want)
	}
	if !strings.Contains(logs.String(), "lockGenerations=5") {
		t.Fatalf("the maintenance didn't log 5 deleted generations: %s", logs.String())
	}

	// A still holds "leader": B can't take it, A renews it, and B takes it once A lets go.
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	_, err = b.Lock(short, "leader", time.Minute)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("B's Lock of A's held lock after the sweep = %v, want a deadline", err)
	}
	must(t, held.Renew(ctx, time.Minute))
	held.Unlock()
	ub, err := b.Lock(ctx, "leader", time.Minute)
	must(t, err)
	ub.Unlock()
}
