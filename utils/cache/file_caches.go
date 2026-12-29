package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/djherbis/fscache"
	"github.com/dustin/go-humanize"
	"github.com/hashicorp/go-multierror"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/log"
)

// Item represents an item that can be cached. It must implement the Key method that returns a unique key for a
// given item.
type Item interface {
	Key() string
}

// ReadFunc is a function that retrieves the data to be cached. It receives the Item to be cached and returns
// an io.Reader with the data and an error.
type ReadFunc func(ctx context.Context, item Item) (io.Reader, error)

// FileCache is designed to cache data on the filesystem to improve performance by avoiding repeated data
// retrieval operations.
//
// While the cache is initializing or disabled, Get reads straight from the source. Retrieval errors
// go to the caller, and nothing is cached.
type FileCache interface {

	// Get retrieves data from the cache. This method checks if the data is already cached. If it is, it
	// returns the cached data. If not, it retrieves the data using the provided getReader function and caches it.
	//
	// Example Usage:
	//
	//	s, err := fc.Get(context.Background(), cacheKey("testKey"))
	//	if err != nil {
	//	    log.Fatal(err)
	//	}
	//	defer s.Close()
	//
	//	data, err := io.ReadAll(s)
	//	if err != nil {
	//	    log.Fatal(err)
	//	}
	//	fmt.Println(string(data))
	Get(ctx context.Context, item Item) (*CachedStream, error)

	// Available checks if the cache is available
	Available(ctx context.Context) bool

	// Disabled reports if the cache has been permanently disabled
	Disabled(ctx context.Context) bool
}

// NewFileCache creates a new FileCache. This function initializes the cache and starts it in the background.
//
//	name: A string representing the name of the cache.
//	cacheSize: A string representing the maximum size of the cache (e.g., "1KB", "10MB").
//	cacheFolder: A string representing the folder where the cache files will be stored.
//	maxItems: An integer representing the maximum number of items the cache can hold.
//	getReader: A function of type ReadFunc that retrieves the data to be cached.
//
// Example Usage:
//
//	fc := NewFileCache("exampleCache", "10MB", "cacheFolder", 100, func(ctx context.Context, item Item) (io.Reader, error) {
//	    // Implement the logic to retrieve the data for the given item
//	    return strings.NewReader(item.Key()), nil
//	})
func NewFileCache(name, cacheSize, cacheFolder string, maxItems int, getReader ReadFunc) FileCache {
	fc := &fileCache{
		name:        name,
		cacheSize:   cacheSize,
		cacheFolder: filepath.FromSlash(cacheFolder),
		maxItems:    maxItems,
		getReader:   getReader,
		mutex:       &sync.RWMutex{},
		opening:     make(map[string]*openCall),
	}

	go func() {
		start := time.Now()
		cache, sfs, haunter, err := newFSCache(fc.name, fc.cacheSize, fc.cacheFolder, fc.maxItems)
		fc.mutex.Lock()
		defer fc.mutex.Unlock()
		fc.cache = cache
		fc.fs = sfs
		fc.haunter = haunter
		fc.disabled = cache == nil || err != nil
		log.Info("Finished initializing cache", "cache", fc.name, "maxSize", fc.cacheSize, "elapsedTime", time.Since(start))
		fc.ready.Store(true)
		if err != nil {
			log.Error(fmt.Sprintf("Cache %s will be DISABLED due to previous errors", "name"), fc.name, err)
		}
		if fc.disabled {
			log.Debug("Cache DISABLED", "cache", fc.name, "size", fc.cacheSize)
		}
	}()

	return fc
}

type openCall struct {
	done        chan struct{}
	err         error
	ctxCanceled bool
	waiters     int
}

type fileCache struct {
	name        string
	cacheSize   string
	cacheFolder string
	maxItems    int
	cache       fscache.Cache
	fs          *spreadFS
	haunter     *fileHaunter
	getReader   ReadFunc
	disabled    bool
	ready       atomic.Bool
	mutex       *sync.RWMutex
	openMu      sync.Mutex
	opening     map[string]*openCall
}

func (fc *fileCache) Available(_ context.Context) bool {
	fc.mutex.RLock()
	defer fc.mutex.RUnlock()

	return fc.ready.Load() && !fc.disabled
}

func (fc *fileCache) Disabled(_ context.Context) bool {
	fc.mutex.RLock()
	defer fc.mutex.RUnlock()

	return fc.disabled
}

func (fc *fileCache) invalidate(ctx context.Context, key string) error {
	if !fc.Available(ctx) {
		log.Debug(ctx, "Cache not initialized yet. Cannot invalidate key", "cache", fc.name, "key", key)
		return nil
	}
	if !fc.cache.Exists(key) {
		return nil
	}
	err := fc.cache.Remove(key)
	if err != nil {
		log.Warn(ctx, "Error removing key from cache", "cache", fc.name, "key", key, err)
	}
	return err
}

func (fc *fileCache) Get(ctx context.Context, arg Item) (*CachedStream, error) {
	if !fc.Available(ctx) {
		log.Debug(ctx, "Cache not initialized yet. Reading data directly from reader", "cache", fc.name)
		reader, err := fc.getReader(ctx, arg)
		if err != nil {
			return nil, err
		}
		return &CachedStream{Reader: reader}, nil
	}

	key := arg.Key()
	r, w, call, err := fc.acquire(ctx, key)
	if err != nil {
		return nil, err
	}

	cached := w == nil

	if !cached {
		log.Trace(ctx, "Cache MISS", "cache", fc.name, "key", key)
		var reader io.Reader
		var openErr error
		handedOff := false
		defer func() {
			if !handedOff {
				if openErr == nil {
					openErr = errors.New("cache reader panicked")
				}
				fc.abortOpen(ctx, key, r, w, call, openErr)
			}
		}()

		reader, openErr = fc.getReader(ctx, arg)
		if openErr != nil {
			return nil, openErr
		}
		handedOff = true
		go func() {
			if err := fc.copyAndClose(ctx, key, w, reader); err != nil {
				log.Debug(ctx, "Error storing file in cache", "cache", fc.name, "key", key, err)
				_ = fc.invalidate(ctx, key)
			} else {
				log.Trace(ctx, "File successfully stored in cache", "cache", fc.name, "key", key)
			}
		}()
		fc.finishOpen(key, call, nil)
	}

	// If it is in the cache, check if the stream is done being written. If so, return a ReadSeeker
	if cached {
		size := getFinalCachedSize(r)
		if size >= 0 {
			log.Trace(ctx, "Cache HIT", "cache", fc.name, "key", key, "size", size)
			sr := io.NewSectionReader(r, 0, size)
			return &CachedStream{
				Reader: sr,
				Seeker: sr,
				Closer: r,
				Cached: true,
			}, nil
		} else {
			log.Trace(ctx, "Cache HIT", "cache", fc.name, "key", key)
		}
	}

	// All other cases, just return the cache reader, without Seek capabilities
	return &CachedStream{Reader: r, Cached: cached}, nil
}

// acquire coordinates concurrent Gets while a miss is still running getReader, so waiters
// either attach to a live stream or receive the open error directly instead of an empty EOF.
func (fc *fileCache) acquire(ctx context.Context, key string) (fscache.ReadAtCloser, io.WriteCloser, *openCall, error) {
	retriedMissing := false
	for {
		fc.openMu.Lock()
		if call, ok := fc.opening[key]; ok {
			call.waiters++
			fc.openMu.Unlock()
			select {
			case <-call.done:
			case <-ctx.Done():
				return nil, nil, nil, ctx.Err()
			}
			if call.err != nil {
				if call.ctxCanceled && ctx.Err() == nil {
					continue
				}
				return nil, nil, nil, call.err
			}
			continue
		}

		r, w, err := fc.cache.Get(key)
		if errors.Is(err, fs.ErrNotExist) && !retriedMissing {
			// The entry outlived its data file. Drop it and retry, or every future Get
			// for this key fails for the rest of the process's life.
			fc.openMu.Unlock()
			retriedMissing = true
			log.Debug(ctx, "Cache entry lost its data file. Re-fetching", "cache", fc.name, "key", key)
			_ = fc.invalidate(ctx, key)
			continue
		}
		if err != nil {
			fc.openMu.Unlock()
			return nil, nil, nil, err
		}
		var call *openCall
		if w != nil {
			call = &openCall{done: make(chan struct{})}
			fc.opening[key] = call
		}
		fc.openMu.Unlock()
		return r, w, call, nil
	}
}

func (fc *fileCache) abortOpen(ctx context.Context, key string, r io.Closer, w io.WriteCloser, call *openCall, err error) {
	if cw, ok := w.(interface{ CloseWithError(error) error }); ok {
		_ = cw.CloseWithError(err)
	} else {
		_ = w.Close()
	}
	_ = r.Close()
	_ = fc.invalidate(ctx, key)
	call.ctxCanceled = ctx.Err() != nil
	fc.finishOpen(key, call, err)
}

func (fc *fileCache) finishOpen(key string, call *openCall, err error) {
	call.err = err
	fc.openMu.Lock()
	delete(fc.opening, key)
	fc.openMu.Unlock()
	close(call.done)
}

// CachedStream is a wrapper around an io.ReadCloser that allows reading from a cache.
type CachedStream struct {
	io.Reader
	io.Seeker
	io.Closer
	Cached bool
}

// Size returns the length of a fully written cache hit, or -1 when the length is not known yet.
func (s *CachedStream) Size() int64 {
	if sr, ok := s.Reader.(*io.SectionReader); ok {
		return sr.Size()
	}
	return -1
}

func (s *CachedStream) Close() error {
	if s.Closer != nil {
		return s.Closer.Close()
	}
	if c, ok := s.Reader.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

func getFinalCachedSize(r fscache.ReadAtCloser) int64 {
	cr, ok := r.(*fscache.CacheReader)
	if ok {
		size, final, err := cr.Size()
		if final && err == nil {
			return size
		}
	}
	return -1
}

// errEmptyEntry makes Get drop an entry with no data, instead of serving it on every later hit.
var errEmptyEntry = errors.New("source returned no data")

// copyAndClose marks the entry complete before closing w, so EOF implies the entry is settled on disk.
func (fc *fileCache) copyAndClose(ctx context.Context, key string, w io.WriteCloser, r io.Reader) error {
	n, err := io.Copy(w, r)
	if err != nil {
		err = fmt.Errorf("copying data to cache: %w", err)
	}
	if c, ok := r.(io.Closer); ok {
		if cErr := c.Close(); cErr != nil {
			err = multierror.Append(err, fmt.Errorf("closing source stream: %w", cErr))
		}
	}
	if err == nil {
		if n > 0 {
			fc.haunter.AddWritten(n)
			fc.markComplete(ctx, key)
		}
	} else if cw, ok := w.(interface{ CloseWithError(error) error }); ok {
		// Cancel instead of close, so readers fail with the cause rather than
		// draining a truncated entry to a clean EOF.
		if cErr := cw.CloseWithError(err); cErr != nil {
			// Join, not Append: err is now shared with readers and must not be mutated.
			return errors.Join(err, fmt.Errorf("closing cache writer: %w", cErr))
		}
		return err
	} else {
		log.Warn(ctx, "Cache writer cannot report failures; readers will see a truncated entry as a clean EOF",
			"cache", fc.name, "key", key, err)
	}
	if cErr := w.Close(); cErr != nil {
		err = multierror.Append(err, fmt.Errorf("closing cache writer: %w", cErr))
	}
	if err == nil && n == 0 {
		return errEmptyEntry
	}
	return err
}

// markComplete records on disk that the entry for key was written in full,
// so it is eligible for adoption after a restart (see spreadFS.Reload).
func (fc *fileCache) markComplete(ctx context.Context, key string) {
	if fc.fs == nil {
		return
	}
	if err := fc.fs.MarkComplete(key); err != nil {
		log.Warn(ctx, "Error writing cache completion marker", "cache", fc.name, "key", key, err)
	}
}

func newFSCache(name, cacheSize, cacheFolder string, maxItems int) (fscache.Cache, *spreadFS, *fileHaunter, error) {
	size, err := humanize.ParseBytes(cacheSize)
	if err != nil {
		log.Error("Invalid cache size. Using default size", "cache", name, "size", cacheSize,
			"defaultSize", humanize.Bytes(consts.DefaultCacheSize))
		size = consts.DefaultCacheSize
	}
	if size == 0 {
		log.Warn(name + " cache disabled")
		return nil, nil, nil, nil
	}

	lru := NewFileHaunter(name, maxItems, size, consts.DefaultCacheSizeCheckInterval)
	h := fscache.NewLRUHaunterStrategy(lru)
	cacheFolder = filepath.Join(conf.Server().CacheFolder.MustPath(), cacheFolder)

	var fs *spreadFS
	log.Info(fmt.Sprintf("Creating %s cache", name), "path", cacheFolder, "maxSize", humanize.Bytes(size))
	fs, err = NewSpreadFS(cacheFolder, 0755)
	if err != nil {
		log.Error(fmt.Sprintf("Error initializing %s cache FS", name), err)
		return nil, nil, nil, err
	}

	ck, err := fscache.NewCacheWithHaunter(fs, h)
	if err != nil {
		log.Error(fmt.Sprintf("Error initializing %s cache", name), err)
		return nil, nil, nil, err
	}
	ck.SetKeyMapper(fs.KeyMapper)

	return ck, fs, lru, nil
}
