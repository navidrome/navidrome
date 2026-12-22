package subsonic

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("authLimiter", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	acquire := func(l *authLimiter, key string) (*authSlot, bool) {
		GinkgoHelper()
		return l.acquire(ctx, key)
	}

	It("blocks a key after the configured number of failures", func() {
		l := newAuthLimiter(2, time.Minute)
		for range 2 {
			slot, ok := acquire(l, "k")
			Expect(ok).To(BeTrue())
			slot.release(authWrongSecret)
		}

		_, ok := acquire(l, "k")
		Expect(ok).To(BeFalse())
	})

	It("never counts successful checks", func() {
		l := newAuthLimiter(2, time.Minute)
		for range 50 {
			slot, ok := acquire(l, "k")
			Expect(ok).To(BeTrue())
			slot.release(authPassed)
		}
	})

	It("keeps keys independent", func() {
		l := newAuthLimiter(1, time.Minute)
		slot, _ := acquire(l, "a")
		slot.release(authWrongSecret)
		_, ok := acquire(l, "a")
		Expect(ok).To(BeFalse())

		_, ok = acquire(l, "b")
		Expect(ok).To(BeTrue())
	})

	It("waits for an in-flight check instead of failing the request", func() {
		l := newAuthLimiter(1, time.Minute)
		held, ok := acquire(l, "k")
		Expect(ok).To(BeTrue())

		waiting := make(chan bool, 1)
		go func() {
			slot, ok := l.acquire(ctx, "k")
			slot.release(authPassed)
			waiting <- ok
		}()
		Consistently(waiting, 50*time.Millisecond).ShouldNot(Receive())

		held.release(authPassed)
		Eventually(waiting).Should(Receive(BeTrue()))
	})

	It("stops waiting when the request is canceled", func() {
		l := newAuthLimiter(1, time.Minute)
		held, _ := acquire(l, "k")
		DeferCleanup(func() { held.release(authPassed) })

		canceled, cancel := context.WithCancel(ctx)
		cancel()
		_, ok := l.acquire(canceled, "k")
		Expect(ok).To(BeFalse())
	})

	It("does not let concurrent guesses overshoot the limit", func() {
		l := newAuthLimiter(5, time.Minute)
		hold := make(chan struct{})
		var checks atomic.Int32
		var wg sync.WaitGroup
		for range 50 {
			wg.Go(func() {
				slot, ok := l.acquire(ctx, "k")
				if !ok {
					return
				}
				checks.Add(1)
				<-hold
				slot.release(authWrongSecret)
			})
		}

		Eventually(checks.Load).Should(Equal(int32(5)))
		Consistently(checks.Load, 100*time.Millisecond).Should(Equal(int32(5)))
		close(hold)
		wg.Wait()

		_, ok := acquire(l, "k")
		Expect(ok).To(BeFalse())
	})

	Context("when many keys fail", func() {
		fail := func(l *authLimiter, key string, outcome authOutcome) {
			GinkgoHelper()
			slot, ok := acquire(l, key)
			Expect(ok).To(BeTrue())
			slot.release(outcome)
		}

		It("stops counting unknown ids when full, still counting wrong secrets", func() {
			l := newAuthLimiter(2, time.Minute)
			for i := range maxFailingKeys + 100 {
				fail(l, fmt.Sprint("unknown", i), authUnknownID)
			}
			Expect(l.keys).To(HaveLen(maxFailingKeys))

			fail(l, "user", authWrongSecret)
			fail(l, "user", authWrongSecret)
			_, ok := acquire(l, "user")
			Expect(ok).To(BeFalse())
		})

		It("does not let unknown ids block anyone else", func() {
			l := newAuthLimiter(2, time.Minute)
			for i := range maxFailingKeys + 100 {
				fail(l, fmt.Sprint("unknown", i), authUnknownID)
				fail(l, fmt.Sprint("unknown", i), authUnknownID)
			}

			slot, ok := acquire(l, "user")
			Expect(ok).To(BeTrue())
			slot.release(authPassed)
		})

		It("stops counting new wrong secrets when full, without blocking them", func() {
			l := newAuthLimiter(1, time.Minute)
			for i := range maxFailingKeys + 100 {
				fail(l, fmt.Sprint("user", i), authWrongSecret)
			}
			Expect(l.keys).To(HaveLen(maxFailingKeys))

			fail(l, "late", authWrongSecret)
			fail(l, "late", authWrongSecret)
		})
	})

	DescribeTable("authOutcomeOf only counts missing ids apart from wrong secrets",
		func(err error, want authOutcome) {
			Expect(authOutcomeOf(err)).To(Equal(want))
		},
		Entry("unknown user or key", model.ErrNotFound, authUnknownID),
		Entry("wrong password or token", model.ErrInvalidAuth, authWrongSecret),
		Entry("server error", errors.New("db down"), authPassed),
		Entry("success", nil, authPassed),
	)

	It("allows everything when the limit is disabled", func() {
		l := newAuthLimiter(0, time.Minute)
		for range 10 {
			slot, ok := acquire(l, "k")
			Expect(ok).To(BeTrue())
			slot.release(authWrongSecret)
		}
	})
})

// testing/synctest's fake clock needs a *testing.T, which Ginkgo doesn't give.
func TestAuthLimiterWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewWithT(t)
		ctx := t.Context()
		l := newAuthLimiter(1, 20*time.Second)
		for _, key := range []string{"a", "b"} {
			slot, ok := l.acquire(ctx, key)
			g.Expect(ok).To(BeTrue())
			slot.release(authWrongSecret)
		}
		_, ok := l.acquire(ctx, "a")
		g.Expect(ok).To(BeFalse())

		time.Sleep(20 * time.Second)
		slot, ok := l.acquire(ctx, "a")
		g.Expect(ok).To(BeTrue())
		slot.release(authPassed)
		g.Expect(l.keys).To(BeEmpty(), "expired keys must be dropped")
	})
}

func TestAuthLimiterCapFreesAfterWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewWithT(t)
		ctx := t.Context()
		l := newAuthLimiter(1, 20*time.Second)
		for i := range maxFailingKeys {
			slot, _ := l.acquire(ctx, fmt.Sprint("user", i))
			slot.release(authWrongSecret)
		}

		time.Sleep(20 * time.Second)
		slot, ok := l.acquire(ctx, "late")
		g.Expect(ok).To(BeTrue())
		slot.release(authWrongSecret)
		_, ok = l.acquire(ctx, "late")
		g.Expect(ok).To(BeFalse(), "expired failures must free room in the cap")
	})
}
