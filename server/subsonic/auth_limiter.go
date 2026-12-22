package subsonic

import (
	"cmp"
	"context"
	"errors"
	"hash/maphash"
	"sync"
	"time"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
)

// maxFailingKeys caps the keys holding failures, per authOutcome. Past it new failures are not counted:
// harmless for unknown ids, and filling it with wrong secrets takes enough IPs to bypass the limit anyway.
const maxFailingKeys = 10_000

type authOutcome int

const (
	authPassed      authOutcome = iota // also server errors, which are not the client's fault
	authWrongSecret                    // the user or key exists, so guesses must be counted
	authUnknownID                      // nothing to break into, so counting is best effort
)

func authOutcomeOf(err error) authOutcome {
	switch {
	case errors.Is(err, model.ErrNotFound):
		return authUnknownID
	case errors.Is(err, model.ErrInvalidAuth):
		return authWrongSecret
	}
	return authPassed
}

// authLimiter caps failed Subsonic logins per key. Checks run at most `limit` at a time and failures
// are recorded afterwards, so a window admits up to 2*limit-1 guesses and valid requests only wait.
type authLimiter struct {
	limit     int
	window    time.Duration
	seed      maphash.Seed
	mu        sync.Mutex
	keys      map[uint64]*authAttempts // hashed, so a long username costs no more than a short one
	failing   [authUnknownID + 1]int
	lastSweep time.Time
}

type authAttempts struct {
	hash     uint64
	kind     authOutcome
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
	}
}

// acquire reserves a credential check for key, waiting while `limit` checks for the same key are in flight.
// It fails when the key has `limit` failures in the current window, or when ctx ends first.
func (l *authLimiter) acquire(ctx context.Context, key string) (*authSlot, bool) {
	if l == nil {
		return nil, true
	}
	a, ok := l.reserve(key)
	if !ok {
		return nil, false
	}

	select {
	case a.slots <- struct{}{}:
	case <-ctx.Done():
		l.unref(a, authPassed)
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

func (l *authLimiter) reserve(key string) (*authAttempts, bool) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)

	h := maphash.String(l.seed, key)
	a := l.keys[h]
	switch {
	case a == nil:
		a = &authAttempts{hash: h, start: now, slots: make(chan struct{}, l.limit)}
		l.keys[h] = a
	case now.Sub(a.start) >= l.window:
		l.clearFailures(a)
		a.start = now
	}
	if a.failures >= l.limit {
		return nil, false
	}
	a.refs++
	return a, true
}

// unref drops an entry as soon as it is idle with no failures, so only failing keys hold memory.
func (l *authLimiter) unref(a *authAttempts, outcome authOutcome) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if outcome != authPassed && a.failures == 0 && l.failing[outcome] < maxFailingKeys {
		a.kind = outcome
		l.failing[outcome]++
	}
	if a.kind != authPassed && outcome != authPassed {
		a.failures++
	}
	a.refs--
	if a.refs == 0 && a.failures == 0 {
		delete(l.keys, a.hash)
	}
}

func (l *authLimiter) clearFailures(a *authAttempts) {
	if a.failures > 0 {
		l.failing[a.kind]--
	}
	a.failures, a.kind = 0, authPassed
}

func (s *authSlot) release(outcome authOutcome) {
	if s == nil {
		return
	}
	s.limiter.unref(s.entry, outcome)
	<-s.entry.slots
}

// sweep drops idle expired keys once per window, so memory is bounded by recent attempts.
func (l *authLimiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < l.window {
		return
	}
	for h, a := range l.keys {
		if a.refs == 0 && now.Sub(a.start) >= l.window {
			l.clearFailures(a)
			delete(l.keys, h)
		}
	}
	l.lastSweep = now
}
