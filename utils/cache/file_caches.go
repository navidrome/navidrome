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
		active:      make(map[string]*fileAccess),
	}

	go func() {
		start := time.Now()
		cache, sfs, err := newFSCache(fc.name, fc.cacheSize, fc.cacheFolder, fc.maxItems)
		fc.mutex.Lock()
		defer fc.mutex.Unlock()
		fc.cache = cache
		fc.fs = sfs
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

type fileCache struct {
	name        string
	cacheSize   string
	cacheFolder string
	maxItems    int
	cache       fscache.Cache
	fs          *spreadFS
	getReader   ReadFunc
	disabled    bool
	ready       atomic.Bool
	mutex       sync.RWMutex
	activeMu    sync.Mutex
	active      map[string]*fileAccess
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

// fileAccess keeps lookups out of the gap between fscache forgetting a key
// and removing its file. Streaming and source reads run outside the lock.
type fileAccess struct {
	mu      sync.Mutex
	refs    int  // lock holders and waiters, protected by fileCache.activeMu
	handles int  // open readers and writers, protected by mu
	discard bool // protected by mu
}

func (fc *fileCache) lock(key string) *fileAccess {
	fc.activeMu.Lock()
	a := fc.active[key]
	if a == nil {
		a = &fileAccess{}
		fc.active[key] = a
	}
	a.refs++
	fc.activeMu.Unlock()
	a.mu.Lock()
	return a
}

func (fc *fileCache) unlock(key string, a *fileAccess) {
	if a.handles == 0 && a.discard {
		fc.invalidate(key)
		a.discard = false
	}
	fc.activeMu.Lock()
	a.refs--
	if a.refs == 0 && a.handles == 0 {
		delete(fc.active, key)
	}
	fc.activeMu.Unlock()
	a.mu.Unlock()
}

func (fc *fileCache) invalidate(key string) {
	if err := fc.cache.Remove(key); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warn("Error removing key from cache", "cache", fc.name, "key", key, err)
	}
}

// lookup returns a nil reader when the caller should read directly from the source.
func (fc *fileCache) lookup(key string) (*cacheReader, io.WriteCloser, error) {
	a := fc.lock(key)
	defer fc.unlock(key, a)
	if a.discard {
		return nil, nil, nil
	}
	r, w, err := fc.cache.Get(key)
	if errors.Is(err, fs.ErrNotExist) {
		// Remove waits for every open handle. The caller may itself hold one.
		if a.handles > 0 {
			return nil, nil, nil
		}
		fc.invalidate(key)
		r, w, err = fc.cache.Get(key)
	}
	if err != nil {
		return nil, nil, err
	}
	a.handles++
	if w != nil {
		a.handles++
	}
	return &cacheReader{r, fc, key}, w, nil
}

type cacheReader struct {
	fscache.ReadAtCloser
	cache *fileCache
	key   string
}

func (r *cacheReader) Close() error {
	err := r.ReadAtCloser.Close()
	a := r.cache.lock(r.key)
	a.handles--
	r.cache.unlock(r.key, a)
	return err
}

func (fc *fileCache) uncached(ctx context.Context, arg Item) (*CachedStream, error) {
	reader, err := fc.getReader(ctx, arg)
	if err != nil {
		return nil, err
	}
	return &CachedStream{Reader: reader}, nil
}

func (fc *fileCache) Get(ctx context.Context, arg Item) (*CachedStream, error) {
	if !fc.Available(ctx) {
		return fc.uncached(ctx, arg)
	}
	key := arg.Key()
	path := fc.fs.KeyMapper(key)
	r, w, err := fc.lookup(path)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return fc.uncached(ctx, arg)
	}
	if w == nil {
		size := getFinalCachedSize(r.ReadAtCloser)
		log.Trace(ctx, "Cache HIT", "cache", fc.name, "key", key, "size", size)
		if size < 0 {
			return &CachedStream{Reader: r, Cached: true}, nil
		}
		sr := io.NewSectionReader(r, 0, size)
		return &CachedStream{Reader: sr, Seeker: sr, Closer: r, Cached: true}, nil
	}

	reader, err := fc.getReader(ctx, arg)
	if err != nil {
		_ = r.Close()
		_ = fc.finishWrite(ctx, path, w, err)
		return nil, err
	}

	log.Trace(ctx, "Cache MISS", "cache", fc.name, "key", key)
	go func() {
		if err := fc.copyAndClose(ctx, path, w, reader); err != nil {
			log.Debug(ctx, "Error storing file in cache", "cache", fc.name, "key", key, err)
		} else {
			log.Trace(ctx, "File successfully stored in cache", "cache", fc.name, "key", key)
		}
	}()
	return &CachedStream{Reader: r}, nil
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

// copyAndClose marks the entry complete before closing w, so EOF implies the entry is settled on disk.
func (fc *fileCache) copyAndClose(ctx context.Context, key string, w io.WriteCloser, r io.Reader) error {
	_, err := io.Copy(w, r)
	if err != nil {
		err = fmt.Errorf("copying data to cache: %w", err)
	}
	if c, ok := r.(io.Closer); ok {
		if cErr := c.Close(); cErr != nil {
			err = multierror.Append(err, fmt.Errorf("closing source stream: %w", cErr))
		}
	}
	return fc.finishWrite(ctx, key, w, err)
}

func (fc *fileCache) finishWrite(ctx context.Context, key string, w io.WriteCloser, err error) error {
	a := fc.lock(key)
	defer fc.unlock(key, a)
	a.handles--

	if err == nil {
		if markerErr := fc.fs.MarkComplete(key); markerErr != nil {
			log.Warn(ctx, "Error writing cache completion marker", "cache", fc.name, "key", key, markerErr)
		}
	} else if cw, ok := w.(interface{ CloseWithError(error) error }); ok {
		// Cancel instead of close, so readers fail with the cause rather than
		// draining a truncated entry to a clean EOF.
		cErr := cw.CloseWithError(err)
		fc.invalidate(key)
		if cErr != nil {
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
	if err != nil {
		// A plain Close leaves readers open, so defer removal until the last one closes.
		fc.fs.removeMarker(key)
		a.discard = true
	}
	return err
}

func newFSCache(name, cacheSize, cacheFolder string, maxItems int) (fscache.Cache, *spreadFS, error) {
	size, err := humanize.ParseBytes(cacheSize)
	if err != nil {
		log.Error("Invalid cache size. Using default size", "cache", name, "size", cacheSize,
			"defaultSize", humanize.Bytes(consts.DefaultCacheSize))
		size = consts.DefaultCacheSize
	}
	if size == 0 {
		log.Warn(name + " cache disabled")
		return nil, nil, nil
	}

	lru := NewFileHaunter(name, maxItems, size, consts.DefaultCacheCleanUpInterval)
	h := fscache.NewLRUHaunterStrategy(lru)
	cacheFolder = filepath.Join(conf.Server().CacheFolder.MustPath(), cacheFolder)

	var fs *spreadFS
	log.Info(fmt.Sprintf("Creating %s cache", name), "path", cacheFolder, "maxSize", humanize.Bytes(size))
	fs, err = NewSpreadFS(cacheFolder, 0755)
	if err != nil {
		log.Error(fmt.Sprintf("Error initializing %s cache FS", name), err)
		return nil, nil, err
	}

	ck, err := fscache.NewCacheWithHaunter(fs, h)
	if err != nil {
		log.Error(fmt.Sprintf("Error initializing %s cache", name), err)
		return nil, nil, err
	}
	ck.SetKeyMapper(fs.KeyMapper)

	return ck, fs, nil
}
