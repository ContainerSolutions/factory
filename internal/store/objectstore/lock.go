package objectstore

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ContainerSolutions/factory/internal/store"
)

// Locks live in the bucket beside the log, never in it (store.md §Object store, Locks): a lock
// is a series of create-only generations, locks/<lock>/<gen>.json, and the newest one says who
// holds it until when. Taking a free or expired lock creates the next generation; renewing
// creates the next one again; releasing creates a released one. Creation is conditional, so
// of two dispatchers after one generation only one gets the next, and a holder whose lease
// was taken over learns it when its renewal finds the generation taken. The newest generation
// is never deleted (a lister would see an older one and create a generation someone else
// already has); the older ones are, by whoever writes a newer one and by the sweep's
// maintenance.
//
// Before, locks were StoreLock records written through the log: the work item locks and the
// leader's renewals were 87% of the AWS kit's log entries, every start replayed them, and a
// dead instance's unexpired leader record held every restart off. A load now skips StoreLock
// records and entries (old logs load as they are).

// lockPrefix holds the lock generations.
const lockPrefix = "locks/"

// lockGenSuffix ends a lock generation's name.
const lockGenSuffix = ".json"

// errLockTaken: the generation a Lock or Renew wanted is someone else's.
var errLockTaken = errors.New("the lock's next generation is taken")

// lockGen is one generation of a lock, as stored.
type lockGen struct {
	// Lock is the lock's name, for a person reading the bucket.
	Lock string `json:"lock"`
	// Holder is the holding store's instance id; Token is random per Lock (a renewal keeps
	// it), so a holder that finds its own token knows the generation is its own.
	Holder string `json:"holder"`
	Token  string `json:"token"`
	// ExpiresAt is when the lease ends, on the holder's store clock. Released generations
	// have none.
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
	Released  bool      `json:"released,omitzero"`
}

// lockDir is the lock's directory under locks/: its name when it is safe as one segment
// (letters, digits, '.', '_' and '-', not starting with '.' or '-'), else ~ and its base64url
// ("wi/<id>" has a '/').
func lockDir(name string) string {
	safe := name != "" && name[0] != '.' && name[0] != '-'
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '.' && r != '_' && r != '-' {
			safe = false
			break
		}
	}
	if safe {
		return lockPrefix + name + "/"
	}
	return lockPrefix + "~" + base64.RawURLEncoding.EncodeToString([]byte(name)) + "/"
}

// lockGenName is generation gen of the lock in dir.
func lockGenName(dir string, gen uint64) string {
	return fmt.Sprintf("%s%020d%s", dir, gen, lockGenSuffix)
}

// lockState is a lock's generations as listed: the newest, and the older ones to delete.
type lockState struct {
	newest uint64 // 0: the lock has never been taken
	gen    lockGen
	older  []string
}

// readLock lists the lock in dir and reads its newest generation. errMoved when the newest
// listed was deleted meanwhile (a newer one replaced it): list again.
func (s *Store) readLock(ctx context.Context, dir string) (lockState, error) {
	var st lockState
	var names []string
	rctx, cancel := context.WithTimeout(ctx, 4*s.cfg.requestTimeout)
	err := s.b.List(rctx, dir, "", func(o ObjectInfo) error {
		if _, ok := versionOf(o.Name, dir, lockGenSuffix); ok {
			names = append(names, o.Name)
		}
		return nil
	})
	cancel()
	if err != nil {
		return st, fmt.Errorf("list %s: %w", dir, err)
	}
	if len(names) == 0 {
		return st, nil
	}
	newest := names[len(names)-1]
	st.newest, _ = versionOf(newest, dir, lockGenSuffix)
	st.older = names[:len(names)-1]
	rctx, cancel = s.requestCtx(ctx)
	data, err := s.b.Get(rctx, newest)
	cancel()
	if errors.Is(err, ErrNotExist) {
		return st, errMoved
	}
	if err != nil {
		return st, fmt.Errorf("read %s: %w", newest, err)
	}
	if err := json.Unmarshal(data, &st.gen); err != nil {
		return st, fmt.Errorf("%w: %s: %w", ErrCorrupt, newest, err)
	}
	return st, nil
}

// free reports whether a lock whose newest generation is st's can be taken at now.
func (st lockState) free(now time.Time) bool {
	return st.newest == 0 || st.gen.Released || !now.Before(st.gen.ExpiresAt)
}

// putLockGen creates generation gen of the lock in dir. Taken by someone else is errLockTaken;
// taken by this hold (an SDK retry that landed) is success. An unknown outcome is read back,
// and created once more when it didn't land, as a log entry is.
func (s *Store) putLockGen(ctx context.Context, dir string, gen uint64, g lockGen) error {
	name := lockGenName(dir, gen)
	data, err := json.Marshal(g)
	if err != nil {
		return fmt.Errorf("encode %s: %w", name, err)
	}
	var lastErr error
	for range createAttempts {
		rctx, cancel := s.requestCtx(ctx)
		err := s.b.Create(rctx, name, data)
		cancel()
		if err == nil {
			return nil
		}
		taken := errors.Is(err, ErrExists)
		rctx, cancel = s.requestCtx(context.WithoutCancel(ctx))
		got, gerr := s.b.Get(rctx, name)
		cancel()
		switch {
		case gerr == nil:
			var cur lockGen
			if json.Unmarshal(got, &cur) == nil && cur.Holder == g.Holder && cur.Token == g.Token && cur.Released == g.Released {
				return nil
			}
			return errLockTaken
		case errors.Is(gerr, ErrNotExist) && taken:
			return errLockTaken // taken, then replaced by a newer generation
		case errors.Is(gerr, ErrNotExist):
		case taken:
			return fmt.Errorf("%s is taken and can't be read: %w", name, gerr)
		default:
			return fmt.Errorf("create %s: outcome unknown (%w), and reading it back failed: %w", name, err, gerr)
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return fmt.Errorf("create %s: %w", name, lastErr)
}

// dropLockGens deletes older generations, best effort: what is left is the maintenance's.
func (s *Store) dropLockGens(ctx context.Context, names []string) {
	for _, name := range names {
		if err := s.deleteObject(context.WithoutCancel(ctx), name); err != nil {
			s.log.Debug("store: delete an old lock generation", "object", name, "err", err)
		}
	}
}

// Lock implements store.Store with a lock in the bucket, outside the log (above), so it holds
// across every dispatcher on the bucket. It takes the lock when its newest generation is
// released or expired, by creating the next one, then syncs, so the new holder sees every
// write the previous one made under it (a lock in the log gave that for free). While another holder has it, Lock waits
// until it is released or expires, or ctx ends: it wakes on a local Unlock, on the store's
// clock reaching the expiry, and every second to see other dispatchers' releases. A store
// that stopped writing takes no lock (ErrReadOnly).
func (s *Store) Lock(ctx context.Context, name string, ttl time.Duration) (store.Unlock, error) {
	k := store.Key{Name: name}
	if name == "" {
		return nil, store.Errorf("lock", k, store.ErrInvalid, "missing name")
	}
	if ttl <= 0 {
		return nil, store.Errorf("lock", k, store.ErrInvalid, "ttl must be positive, got %s", ttl)
	}
	dir := lockDir(name)
	for {
		if err := ctx.Err(); err != nil {
			return nil, store.Errorf("lock", k, err, "")
		}
		if err := s.writable("lock", k); err != nil {
			return nil, err
		}
		wake := s.lockWakeCh()
		st, err := s.readLock(ctx, dir)
		if errors.Is(err, errMoved) {
			continue
		}
		if err != nil {
			return nil, store.Errorf("lock", k, err, "")
		}
		now := s.clk.Now()
		if st.free(now) {
			l := &lease{s: s, name: name, dir: dir, gen: st.newest + 1,
				g: lockGen{Lock: name, Holder: s.id, Token: randomHex(8), ExpiresAt: now.Add(ttl)}}
			err := s.putLockGen(ctx, dir, l.gen, l.g)
			if errors.Is(err, errLockTaken) {
				continue // someone else took it first: look again
			}
			if err != nil {
				return nil, store.Errorf("lock", k, err, "")
			}
			if st.newest > 0 {
				s.dropLockGens(ctx, append(st.older, lockGenName(dir, st.newest)))
			}
			// The holder reads what the last one wrote under the lock: those writes are in the
			// log before its release, and this sync started after the release was seen.
			if err := s.Sync(ctx); err != nil {
				l.Unlock()
				return nil, store.Errorf("lock", k, err, "sync after taking the lock")
			}
			return l, nil
		}

		expiry := s.clk.NewTimerAt(st.gen.ExpiresAt)
		tick := s.clk.NewTimer(lockSync)
		select {
		case <-ctx.Done():
		case <-wake:
		case <-expiry.C():
		case <-tick.C():
		}
		expiry.Stop()
		tick.Stop()
	}
}

// lease is a held lock: the generation this holder last wrote.
type lease struct {
	s    *Store
	name string
	dir  string

	mu       sync.Mutex
	gen      uint64
	g        lockGen
	released bool
}

var _ store.Unlock = (*lease)(nil)

// Renew implements store.Unlock: it creates the next generation with the new expiry.
// ErrLockLost when the lease expired or was released, or the next generation is someone
// else's (they took over the expired lock).
func (l *lease) Renew(ctx context.Context, ttl time.Duration) error {
	k := store.Key{Name: l.name}
	if err := ctx.Err(); err != nil {
		return store.Errorf("renew", k, err, "")
	}
	if ttl <= 0 {
		return store.Errorf("renew", k, store.ErrInvalid, "ttl must be positive, got %s", ttl)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return store.Errorf("renew", k, store.ErrLockLost, "released")
	}
	if err := l.s.writable("renew", k); err != nil {
		return err
	}
	now := l.s.clk.Now()
	if !now.Before(l.g.ExpiresAt) {
		return store.Errorf("renew", k, store.ErrLockLost, "expired at %s", l.g.ExpiresAt.Format(time.RFC3339Nano))
	}
	next := l.g
	next.ExpiresAt = now.Add(ttl)
	switch err := l.s.putLockGen(ctx, l.dir, l.gen+1, next); {
	case err == nil:
		l.s.dropLockGens(ctx, []string{lockGenName(l.dir, l.gen)})
		l.gen, l.g = l.gen+1, next
		return nil
	case errors.Is(err, errLockTaken):
		l.released = true
		return store.Errorf("renew", k, store.ErrLockLost, "taken over")
	default:
		return store.Errorf("renew", k, err, "")
	}
}

// Unlock implements store.Unlock: it creates a released generation after this holder's, so it
// never releases a lock someone else took over after it expired (their generation is there
// first). It writes under its own deadline; a failure is logged at warn and the lock is held
// until it expires.
func (l *lease) Unlock() {
	l.mu.Lock()
	if l.released {
		l.mu.Unlock()
		return
	}
	l.released = true
	gen, g := l.gen, l.g
	l.mu.Unlock()

	s := l.s
	ctx, cancel := context.WithTimeout(context.Background(), 2*s.cfg.requestTimeout)
	defer cancel()
	rel := lockGen{Lock: g.Lock, Holder: g.Holder, Token: g.Token, Released: true}
	err := s.putLockGen(ctx, l.dir, gen+1, rel)
	switch {
	case err == nil, errors.Is(err, errLockTaken):
		s.dropLockGens(ctx, []string{lockGenName(l.dir, gen)})
	default:
		s.log.Warn("store: unlock failed; the lock is held until it expires", "lock", l.name, "expiresAt", g.ExpiresAt, "err", err)
	}
	s.wakeLocks()
}

// sweepLockGens deletes every lock generation that isn't its lock's newest (a crash or a
// failed delete left it), and returns how many.
func (s *Store) sweepLockGens(ctx context.Context) (int, error) {
	byDir := map[string][]string{}
	rctx, cancel := context.WithTimeout(ctx, 4*s.cfg.requestTimeout)
	err := s.b.List(rctx, lockPrefix, "", func(o ObjectInfo) error {
		i := strings.LastIndexByte(o.Name, '/')
		if i < 0 {
			return nil
		}
		dir := o.Name[:i+1]
		if _, ok := versionOf(o.Name, dir, lockGenSuffix); ok {
			byDir[dir] = append(byDir[dir], o.Name)
		}
		return nil
	})
	cancel()
	if err != nil {
		return 0, fmt.Errorf("list %s: %w", lockPrefix, err)
	}
	n := 0
	var errs []error
	for _, names := range byDir {
		for _, name := range names[:len(names)-1] { // listed in name order: the newest is last
			if err := s.deleteObject(ctx, name); err != nil {
				errs = append(errs, err)
				continue
			}
			n++
		}
	}
	return n, errors.Join(errs...)
}
