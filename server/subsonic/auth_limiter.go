package subsonic

import (
	"cmp"
	"context"
	"hash/maphash"
	"sync"
	"time"

	"github.com/navidrome/navidrome/consts"
)

const (
	// maxAuthKeysPerIP sends an IP's further new keys to one shared entry, so one client cannot grow the table.
	maxAuthKeysPerIP = 32
	// maxAuthKeys stops tracking new keys when full. Filling it takes enough IPs to bypass a per-IP limit anyway.
	maxAuthKeys = 10_000
)

// authLimiter caps failed Subsonic logins per client IP and key. Checks run at most `limit` at a time and
// failures are recorded afterwards, so a window admits up to 2*limit-1 guesses and valid requests only wait.
type authLimiter struct {
	limit     int
	window    time.Duration
	seed      maphash.Seed
	mu        sync.Mutex
	keys      map[uint64]*authAttempts // hashed, so a long username costs no more than a short one
	perIP     map[string]int
	lastSweep time.Time
}

type authAttempts struct {
	ip       string
	hash     uint64
	failures int
	start    time.Time
	slots    chan struct{}
	refs     int
}

// authSlot is a reserved credential check. A nil slot releases nothing, which is what a disabled
// limiter hands back.
type authSlot struct {
	limiter *authLimiter
	entry   *authAttempts
}

// newAuthLimiter returns nil when limit is not positive. A nil limiter allows everything.
func newAuthLimiter(limit int, window time.Duration) *authLimiter {
	if limit <= 0 {
		return nil
	}
	return &authLimiter{
		limit:  limit,
		window: cmp.Or(window, consts.DefaultAuthWindowLength),
		seed:   maphash.MakeSeed(),
		keys:   map[uint64]*authAttempts{},
		perIP:  map[string]int{},
	}
}

// acquire reserves a credential check for key from ip, waiting while `limit` checks for the same key are in
// flight. It fails when the key has `limit` failures in the current window, or when ctx ends first.
func (l *authLimiter) acquire(ctx context.Context, ip, key string) (*authSlot, bool) {
	if l == nil {
		return nil, true
	}
	a, ok := l.reserve(ip, key)
	if a == nil {
		return nil, ok
	}

	select {
	case a.slots <- struct{}{}:
	case <-ctx.Done():
		l.unref(a, false)
		return nil, false
	}

	l.mu.Lock()
	blocked := a.failures >= l.limit
	if blocked {
		a.refs--
	}
	l.mu.Unlock()
	if blocked {
		<-a.slots
		return nil, false
	}
	return &authSlot{limiter: l, entry: a}, true
}

// reserve returns a nil entry with true when the table is full, leaving that check unlimited.
func (l *authLimiter) reserve(ip, key string) (*authAttempts, bool) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)

	h := maphash.String(l.seed, ip+"\x00"+key)
	a := l.keys[h]
	if a == nil && l.perIP[ip] >= maxAuthKeysPerIP {
		h = maphash.String(l.seed, ip)
		a = l.keys[h]
	}
	switch {
	case a == nil:
		if len(l.keys) >= maxAuthKeys {
			return nil, true
		}
		a = &authAttempts{ip: ip, hash: h, start: now, slots: make(chan struct{}, l.limit)}
		l.keys[h] = a
		l.perIP[ip]++
	case now.Sub(a.start) >= l.window:
		a.failures, a.start = 0, now
	}
	if a.failures >= l.limit {
		return nil, false
	}
	a.refs++
	return a, true
}

// unref drops an entry as soon as it is idle with no failures, so successful logins hold no memory.
func (l *authLimiter) unref(a *authAttempts, failed bool) {
	l.mu.Lock()
	if failed {
		a.failures++
	}
	a.refs--
	if a.refs == 0 && a.failures == 0 {
		l.drop(a)
	}
	l.mu.Unlock()
}

func (l *authLimiter) drop(a *authAttempts) {
	delete(l.keys, a.hash)
	if l.perIP[a.ip]--; l.perIP[a.ip] == 0 {
		delete(l.perIP, a.ip)
	}
}

func (s *authSlot) release(failed bool) {
	if s == nil {
		return
	}
	s.limiter.unref(s.entry, failed)
	<-s.entry.slots
}

// sweep drops idle expired keys once per window, so memory is bounded by recent attempts.
func (l *authLimiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < l.window {
		return
	}
	for _, a := range l.keys {
		if a.refs == 0 && now.Sub(a.start) >= l.window {
			l.drop(a)
		}
	}
	l.lastSweep = now
}
