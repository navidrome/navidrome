package run_test

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/navidrome/navidrome/utils/run"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestRun(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Run Suite")
}

var _ = Describe("Sequentially", func() {
	It("should return nil if all functions succeed", func() {
		err := run.Sequentially(
			func() error { return nil },
			func() error { return nil },
		)
		Expect(err).ToNot(HaveOccurred())
	})

	It("should not run functions after the first failing function", func() {
		expectedErr := errors.New("error in function 1")
		var runCount int
		err := run.Sequentially(
			func() error { runCount++; return expectedErr },
			func() error { runCount++; return nil },
		)
		Expect(err).To(Equal(expectedErr))
		Expect(runCount).To(Equal(1))
	})
})

var _ = Describe("Parallel", func() {
	It("should run all functions in parallel", func() {
		var runCount atomic.Int32
		sync := make(chan struct{})

		parallelFunc := run.Parallel(
			func() error {
				runCount.Add(1)
				<-sync
				runCount.Add(-1)
				return nil
			},
			func() error {
				runCount.Add(1)
				<-sync
				runCount.Add(-1)
				return nil
			},
			func() error {
				runCount.Add(1)
				<-sync
				runCount.Add(-1)
				return nil
			},
		)

		// Run the parallel function in a goroutine
		go func() {
			Expect(parallelFunc()).To(Succeed())
		}()

		// Wait for all functions to start running
		Eventually(func() int32 { return runCount.Load() }).Should(Equal(int32(3)))

		// Release the functions to complete
		close(sync)

		// Wait for all functions to finish
		Eventually(func() int32 { return runCount.Load() }).Should(Equal(int32(0)))
	})

	It("should wait for all functions to complete before returning", func() {
		var completedCount atomic.Int32

		parallelFunc := run.Parallel(
			func() error {
				completedCount.Add(1)
				return nil
			},
			func() error {
				completedCount.Add(1)
				return nil
			},
			func() error {
				completedCount.Add(1)
				return nil
			},
		)

		Expect(parallelFunc()).To(Succeed())
		Expect(completedCount.Load()).To(Equal(int32(3)))
	})

	It("should return an error even if other functions are still running", func() {
		expectedErr := errors.New("fast error")
		var slowFunctionCompleted bool

		parallelFunc := run.Parallel(
			func() error {
				return expectedErr // Return error immediately
			},
			func() error {
				time.Sleep(50 * time.Millisecond) // Slow function
				slowFunctionCompleted = true
				return nil
			},
		)

		start := time.Now()
		err := parallelFunc()
		duration := time.Since(start)

		Expect(err).To(HaveOccurred())
		// Should wait for all functions to complete, even if one fails early
		Expect(duration).To(BeNumerically(">=", 50*time.Millisecond))
		Expect(slowFunctionCompleted).To(BeTrue())
	})
})
