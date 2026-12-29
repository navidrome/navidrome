package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// Call NewFileCache and wait for it to be ready
func callNewFileCache(name, cacheSize, cacheFolder string, maxItems int, getReader ReadFunc) *fileCache {
	fc := NewFileCache(name, cacheSize, cacheFolder, maxItems, getReader).(*fileCache)
	Eventually(func() bool { return fc.ready.Load() }, 10*time.Second).Should(BeTrue())
	return fc
}

var _ = Describe("File Caches", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		tmpDir, _ := os.MkdirTemp("", "file_caches")
		DeferCleanup(func() {
			_ = os.RemoveAll(tmpDir)
		})
		conf.Update(func(c *conf.Options) { c.CacheFolder = conf.NewDir(tmpDir) })
	})

	Describe("NewFileCache", func() {
		It("creates the cache folder", func() {
			Expect(callNewFileCache("test", "1k", "test", 0, nil)).ToNot(BeNil())

			_, err := os.Stat(filepath.Join(conf.Server().CacheFolder.String(), "test"))
			Expect(os.IsNotExist(err)).To(BeFalse())
		})

		It("creates the cache folder with invalid size", func() {
			fc := callNewFileCache("test", "abc", "test", 0, nil)
			Expect(fc.cache).ToNot(BeNil())
			Expect(fc.disabled).To(BeFalse())
		})

		It("reports when cache is disabled", func() {
			fc := callNewFileCache("test", "0", "test", 0, nil)
			Expect(fc.Disabled(ctx)).To(BeTrue())
			fc = callNewFileCache("test", "1KB", "test", 0, nil)
			Expect(fc.Disabled(ctx)).To(BeFalse())
		})
	})

	Describe("FileCache", func() {
		It("caches data if cache is enabled", func() {
			called := false
			fc := callNewFileCache("test", "1KB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
				called = true
				return strings.NewReader(arg.Key()), nil
			})
			// First call is a MISS
			s, err := fc.Get(ctx, &testArg{"test"})
			Expect(err).ToNot(HaveOccurred())
			Expect(s.Cached).To(BeFalse())
			Expect(s.Closer).To(BeNil())
			Expect(s.Size()).To(Equal(int64(-1)))
			Expect(io.ReadAll(s)).To(Equal([]byte("test")))

			// Second call is a HIT
			called = false
			s, err = fc.Get(ctx, &testArg{"test"})
			Expect(err).ToNot(HaveOccurred())
			Expect(s.Size()).To(Equal(int64(4)))
			Expect(io.ReadAll(s)).To(Equal([]byte("test")))
			Expect(s.Cached).To(BeTrue())
			Expect(s.Closer).ToNot(BeNil())
			Expect(called).To(BeFalse())
		})

		It("does not cache data if cache is disabled", func() {
			called := false
			fc := callNewFileCache("test", "0", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
				called = true
				return strings.NewReader(arg.Key()), nil
			})
			// First call is a MISS
			s, err := fc.Get(ctx, &testArg{"test"})
			Expect(err).ToNot(HaveOccurred())
			Expect(s.Cached).To(BeFalse())
			Expect(io.ReadAll(s)).To(Equal([]byte("test")))

			// Second call is also a MISS
			called = false
			s, err = fc.Get(ctx, &testArg{"test"})
			Expect(err).ToNot(HaveOccurred())
			Expect(io.ReadAll(s)).To(Equal([]byte("test")))
			Expect(s.Cached).To(BeFalse())
			Expect(called).To(BeTrue())
		})

		It("writes a completion marker after a successful cache write", func() {
			fc := callNewFileCache("test", "1KB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
				return strings.NewReader("complete-data"), nil
			})
			s, err := fc.Get(ctx, &testArg{"markme"})
			Expect(err).ToNot(HaveOccurred())
			_, _ = io.ReadAll(s)
			_ = s.Close()

			// EOF must imply the entry is settled on disk (Windows temp-dir cleanups rely on it).
			dataPath := fcSpreadFS(fc).KeyMapper((&testArg{"markme"}).Key())
			_, statErr := os.Stat(dataPath + ".complete")
			Expect(statErr).ToNot(HaveOccurred())
		})

		It("serves a concurrent reader from an in-progress write and marks complete once", func() {
			pr, pw := io.Pipe()
			fc := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
				return pr, nil // slow, still-being-produced stream
			})

			// First Get → MISS; the cache starts copying pr into the entry in a goroutine.
			s1, err := fc.Get(ctx, &testArg{"live"})
			Expect(err).ToNot(HaveOccurred())

			// Write the first chunk so the entry exists with in-flight bytes,
			// but leave the pipe open so the second reader can attach mid-stream.
			// io.Pipe writes block until the cache goroutine reads them, giving us
			// a deterministic happens-before: the entry is live before we call Get again.
			_, err = pw.Write([]byte("hello "))
			Expect(err).ToNot(HaveOccurred())

			// Second Get while the pipe is still open → attaches to the in-progress entry.
			s2, err := fc.Get(ctx, &testArg{"live"})
			Expect(err).ToNot(HaveOccurred())

			// Drain both readers concurrently; they race against the producer below.
			ch1 := make(chan []byte, 1)
			ch2 := make(chan []byte, 1)
			go func() { b, _ := io.ReadAll(s1); ch1 <- b }()
			go func() { b, _ := io.ReadAll(s2); ch2 <- b }()

			// Deliver the rest of the stream and close; both draining goroutines must see it.
			_, err = pw.Write([]byte("world"))
			Expect(err).ToNot(HaveOccurred())
			Expect(pw.Close()).To(Succeed())

			Expect(string(<-ch1)).To(Equal("hello world"))
			Expect(string(<-ch2)).To(Equal("hello world"))
			_ = s1.Close()
			_ = s2.Close()

			// Exactly one completion marker must appear.
			dataPath := fcSpreadFS(fc).KeyMapper((&testArg{"live"}).Key())
			Eventually(func() bool {
				_, e := os.Stat(dataPath + ".complete")
				return e == nil
			}).Should(BeTrue())

			// Steady-state HIT: full data, Cached flag set.
			s3, err := fc.Get(ctx, &testArg{"live"})
			Expect(err).ToNot(HaveOccurred())
			got3, _ := io.ReadAll(s3)
			_ = s3.Close()
			Expect(s3.Cached).To(BeTrue())
			Expect(string(got3)).To(Equal("hello world"))
		})

		Context("reader errors", func() {
			When("creating a reader fails", func() {
				It("does not cache", func() {
					fc := callNewFileCache("test", "1KB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
						return nil, errors.New("failed")
					})

					_, err := fc.Get(ctx, &testArg{"test"})
					Expect(err).To(MatchError("failed"))
				})
			})
		})

		Context("crash leftover (issue #5636)", func() {
			It("does not serve a partial file left on disk as a complete HIT", func() {
				// First init: writes the migration sentinel.
				fc1 := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
					return strings.NewReader("UNUSED"), nil
				})
				_ = fc1

				// Plant a partial file (no marker), simulating a killed process.
				sfs, err := NewSpreadFS(filepath.Join(conf.Server().CacheFolder.String(), "test"), 0755)
				Expect(err).ToNot(HaveOccurred())
				partialPath := sfs.KeyMapper((&testArg{"track"}).Key())
				Expect(os.MkdirAll(filepath.Dir(partialPath), 0755)).To(Succeed())
				Expect(os.WriteFile(partialPath, []byte("PARTIAL"), 0600)).To(Succeed())

				// "Restart": a fresh cache over the same folder (sentinel present → strict).
				getReaderCalled := false
				fc2 := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
					getReaderCalled = true
					return strings.NewReader("FULL-TRANSCODE"), nil
				})

				s, err := fc2.Get(ctx, &testArg{"track"})
				Expect(err).ToNot(HaveOccurred())
				data, _ := io.ReadAll(s)
				_ = s.Close()

				Expect(getReaderCalled).To(BeTrue()) // re-transcoded, not served stale
				Expect(string(data)).To(Equal("FULL-TRANSCODE"))
			})
		})

		Context("live error path still invalidates", func() {
			It("leaves no data file and no marker after a mid-stream reader error", func() {
				fc := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
					return errFakeReader{errors.New("boom")}, nil
				})
				s, err := fc.Get(ctx, &testArg{"err"})
				Expect(err).ToNot(HaveOccurred())
				_, _ = io.Copy(io.Discard, s)
				_ = s.Close()

				dataPath := fcSpreadFS(fc).KeyMapper((&testArg{"err"}).Key())
				Eventually(func() bool {
					_, e1 := os.Stat(dataPath)
					_, e2 := os.Stat(dataPath + ".complete")
					return os.IsNotExist(e1) && os.IsNotExist(e2)
				}).Should(BeTrue())
			})

			It("gets a writer that can report failures to readers", func() {
				// Without CloseWithError on the fscache writer, a failed write reaches readers as a clean, truncated EOF.
				fc := callNewFileCache("test", "10MB", "test", 0, nil)
				_, w, err := fc.cache.Get("capability")
				Expect(err).ToNot(HaveOccurred())
				DeferCleanup(func() { _ = w.Close() })

				_, ok := w.(interface{ CloseWithError(error) error })
				Expect(ok).To(BeTrue(), "fscache writer lost CloseWithError; check the go.mod replace directive")
			})

			It("fails the reader with the cause instead of a clean EOF", func() {
				fc := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
					return &partialThenErrReader{data: []byte("PARTIAL"), err: errors.New("transcoder died")}, nil
				})
				s, err := fc.Get(ctx, &testArg{"inband"})
				Expect(err).ToNot(HaveOccurred())
				DeferCleanup(func() { _ = s.Close() })

				_, err = io.ReadAll(s)
				Expect(err).To(MatchError(ContainSubstring("transcoder died")))
			})

			It("fails a reader that joined mid-write with the same cause", func() {
				pr, pw := io.Pipe()
				fc := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
					return pr, nil
				})
				s1, err := fc.Get(ctx, &testArg{"joined"})
				Expect(err).ToNot(HaveOccurred())
				DeferCleanup(func() { _ = s1.Close() })

				// The blocking pipe write gives a happens-before: the entry is in flight.
				_, err = pw.Write([]byte("PARTIAL"))
				Expect(err).ToNot(HaveOccurred())

				s2, err := fc.Get(ctx, &testArg{"joined"})
				Expect(err).ToNot(HaveOccurred())
				DeferCleanup(func() { _ = s2.Close() })
				Expect(s2.Cached).To(BeTrue())

				Expect(pw.CloseWithError(errors.New("transcoder died"))).To(Succeed())

				_, err = io.ReadAll(s2)
				Expect(err).To(MatchError(ContainSubstring("transcoder died")))
			})

			It("fails a reader that joined before the producer failed to open", func() {
				started := make(chan struct{})
				release := make(chan struct{})
				fc := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
					close(started)
					<-release
					return nil, errors.New("no image")
				})

				missErr := make(chan error, 1)
				go func() {
					_, err := fc.Get(ctx, &testArg{"unavailable"})
					missErr <- err
				}()
				<-started

				type result struct {
					stream *CachedStream
					err    error
				}
				joined := make(chan result, 1)
				go func() {
					s, err := fc.Get(ctx, &testArg{"unavailable"})
					if s != nil {
						_ = s.Close()
					}
					joined <- result{stream: s, err: err}
				}()

				waitForWaiter(fc, "unavailable")
				close(release)

				Expect(<-missErr).To(MatchError("no image"))
				var r result
				Eventually(joined).Should(Receive(&r))
				Expect(r.stream).To(BeNil())
				Expect(r.err).To(MatchError("no image"))
			})

			It("retries for a waiting reader when the leader's context is canceled", func() {
				started := make(chan struct{})
				var calls atomic.Int32
				fc := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
					if calls.Add(1) == 1 {
						close(started)
						<-ctx.Done()
						return nil, ctx.Err()
					}
					return strings.NewReader("recovered"), nil
				})

				leaderCtx, cancelLeader := context.WithCancel(ctx)
				leaderErr := make(chan error, 1)
				go func() {
					_, err := fc.Get(leaderCtx, &testArg{"cancel-leader"})
					leaderErr <- err
				}()
				<-started

				type result struct {
					data []byte
					err  error
				}
				waiter := make(chan result, 1)
				go func() {
					s, err := fc.Get(ctx, &testArg{"cancel-leader"})
					if err != nil {
						waiter <- result{err: err}
						return
					}
					defer s.Close()
					data, err := io.ReadAll(s)
					waiter <- result{data: data, err: err}
				}()

				waitForWaiter(fc, "cancel-leader")
				cancelLeader()

				Expect(<-leaderErr).To(MatchError(context.Canceled))
				var r result
				Eventually(waiter).Should(Receive(&r))
				Expect(r.err).ToNot(HaveOccurred())
				Expect(string(r.data)).To(Equal("recovered"))
			})

			It("does not write a completion marker when the write fails after partial bytes", func() {
				// Mimics a transcode that produces real output and then dies:
				// the bytes land on disk, but the entry must NOT be marked complete.
				fc := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
					return &partialThenErrReader{data: []byte("PARTIAL-OUTPUT"), err: errors.New("transcoder died")}, nil
				})
				s, err := fc.Get(ctx, &testArg{"partial"})
				Expect(err).ToNot(HaveOccurred())
				_, _ = io.Copy(io.Discard, s)
				_ = s.Close()

				dataPath := fcSpreadFS(fc).KeyMapper((&testArg{"partial"}).Key())
				// The marker must never appear for a failed write. Give the async
				// writer time to finish, then assert the marker stays absent.
				Consistently(func() bool {
					_, e := os.Stat(dataPath + ".complete")
					return os.IsNotExist(e)
				}).Should(BeTrue())
			})
		})

		It("fetches again after an empty result", func() {
			var calls atomic.Int32
			fc := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
				if calls.Add(1) == 1 {
					return strings.NewReader(""), nil
				}
				return strings.NewReader("GOOD"), nil
			})
			get := func(g Gomega) string {
				s, err := fc.Get(ctx, &testArg{"empty"})
				g.Expect(err).ToNot(HaveOccurred())
				data, err := io.ReadAll(s)
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(s.Close()).To(Succeed())
				return string(data)
			}
			Expect(get(Default)).To(BeEmpty())
			Eventually(get).Should(Equal("GOOD"))
		})

		Context("entry outliving its data file", func() {
			It("re-fetches when the data file vanished behind the cache's back", func() {
				var calls atomic.Int32
				fc := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
					calls.Add(1)
					return strings.NewReader("payload"), nil
				})

				s, err := fc.Get(ctx, &testArg{"vanish"})
				Expect(err).ToNot(HaveOccurred())
				Expect(io.ReadAll(s)).To(Equal([]byte("payload")))
				Expect(s.Close()).To(Succeed())

				dataPath := fcSpreadFS(fc).KeyMapper((&testArg{"vanish"}).Key())
				Eventually(func() error { _, e := os.Stat(dataPath); return e }).Should(Succeed())
				Expect(os.Remove(dataPath)).To(Succeed())

				s2, err := fc.Get(ctx, &testArg{"vanish"})
				Expect(err).ToNot(HaveOccurred())
				Expect(io.ReadAll(s2)).To(Equal([]byte("payload")))
				_ = s2.Close()
				Expect(calls.Load()).To(BeNumerically("==", 2))
			})

			It("removes the failed file with its reader still open and caches the retry", func() {
				var n atomic.Int32
				fc := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
					if n.Add(1) == 1 {
						return &partialThenErrReader{data: []byte("PARTIAL"), err: errors.New("died")}, nil
					}
					return strings.NewReader("GOOD"), nil
				})

				key := (&testArg{"deferred"}).Key()
				s1, err := fc.Get(ctx, &testArg{"deferred"})
				Expect(err).ToNot(HaveOccurred())

				// fscache drops the key from its map before unlinking the file.
				dataPath := fcSpreadFS(fc).KeyMapper(key)
				Eventually(func() error { _, err := os.Stat(dataPath); return err }).Should(MatchError(os.ErrNotExist))

				s2, err := fc.Get(ctx, &testArg{"deferred"})
				Expect(err).ToNot(HaveOccurred())
				Expect(io.ReadAll(s2)).To(Equal([]byte("GOOD")))
				Expect(s2.Close()).To(Succeed())
				Expect(s1.Close()).To(Succeed())

				Expect(dataPath).To(BeAnExistingFile())
				Expect(dataPath + ".complete").To(BeAnExistingFile())

				s3, err := fc.Get(ctx, &testArg{"deferred"})
				Expect(err).ToNot(HaveOccurred())
				Expect(s3.Cached).To(BeTrue())
				Expect(io.ReadAll(s3)).To(Equal([]byte("GOOD")))
				_ = s3.Close()
				Expect(n.Load()).To(Equal(int32(2)), "the third Get must be served from cache")
			})

			It("re-fetches when an adopted entry's data file vanished", func() {
				// Entries adopted on startup take a different code path than in-process ones.
				var calls atomic.Int32
				fc := callNewFileCache("test", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
					calls.Add(1)
					return strings.NewReader("payload"), nil
				})
				dataPath := fcSpreadFS(fc).KeyMapper((&testArg{"adopted"}).Key())
				Expect(os.MkdirAll(filepath.Dir(dataPath), 0755)).To(Succeed())
				Expect(os.WriteFile(dataPath, []byte("payload"), 0600)).To(Succeed())
				Expect(fcSpreadFS(fc).MarkComplete(dataPath)).To(Succeed())

				adopted := callNewFileCache("test2", "10MB", "test", 0, func(ctx context.Context, arg Item) (io.Reader, error) {
					calls.Add(1)
					return strings.NewReader("payload"), nil
				})
				Expect(os.Remove(dataPath)).To(Succeed())

				s, err := adopted.Get(ctx, &testArg{"adopted"})
				Expect(err).ToNot(HaveOccurred())
				Expect(io.ReadAll(s)).To(Equal([]byte("payload")))
				_ = s.Close()
			})
		})
	})
})

func TestFileCacheEnforcesMaxSize(t *testing.T) {
	t.Cleanup(conf.SnapshotConfig())
	cacheRoot := t.TempDir()
	conf.Update(func(c *conf.Options) { c.CacheFolder = conf.NewDir(cacheRoot) })

	synctest.Test(t, func(t *testing.T) {
		g := NewWithT(t)
		const maxSize = 1000
		fc := NewFileCache("test", "1000B", "test", 0, func(context.Context, Item) (io.Reader, error) {
			return strings.NewReader(strings.Repeat("x", 100)), nil
		}).(*fileCache)
		synctest.Wait()

		add := func(from, to int) {
			for i := from; i < to; i++ {
				s, err := fc.Get(t.Context(), &testArg{fmt.Sprintf("track-%d", i)})
				g.Expect(err).ToNot(HaveOccurred())
				_, err = io.Copy(io.Discard, s)
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(s.Close()).To(Succeed())
			}
			time.Sleep(consts.DefaultCacheSizeCheckInterval)
			synctest.Wait()
		}
		cachedBytes := func() (total int64) {
			g.Expect(fc.fs.walkDataFiles(func(path string) {
				info, err := os.Stat(path)
				g.Expect(err).ToNot(HaveOccurred())
				total += info.Size()
			})).To(Succeed())
			return total
		}

		add(0, 10)
		g.Expect(cachedBytes()).To(BeEquivalentTo(maxSize), "a cache within its limit must keep every entry")

		for batch := 1; batch <= 3; batch++ {
			add(batch*10, (batch+1)*10)
			g.Expect(cachedBytes()).To(BeEquivalentTo(maxSize*9/10), "a cleanup must leave 10% of headroom")
		}
	})
}

type testArg struct{ s string }

func (t *testArg) Key() string { return t.s }

type errFakeReader struct{ err error }

func (e errFakeReader) Read([]byte) (int, error) { return 0, e.err }

// partialThenErrReader emits data once, then fails — mimicking a transcoder
// that produces some output and then dies mid-stream.
type partialThenErrReader struct {
	data []byte
	err  error
	done bool
}

func (r *partialThenErrReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, r.err
	}
	r.done = true
	return copy(p, r.data), nil
}

func waitForWaiter(fc *fileCache, key string) {
	Eventually(func() int {
		fc.openMu.Lock()
		defer fc.openMu.Unlock()
		if call := fc.opening[key]; call != nil {
			return call.waiters
		}
		return 0
	}).Should(Equal(1))
}

func fcSpreadFS(fc *fileCache) *spreadFS {
	return fc.fs
}
