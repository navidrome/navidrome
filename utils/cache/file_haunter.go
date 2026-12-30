package cache

import (
	"sort"
	"sync/atomic"
	"time"

	"github.com/djherbis/fscache"
	"github.com/dustin/go-humanize"
	"github.com/navidrome/navidrome/log"
)

type haunterKV struct {
	key  string
	info fscache.FileInfo
}

// NewFileHaunter returns an LRU haunter that removes empty files and enforces maxItems and maxSize (0 = no limit).
// Every period it checks in-memory totals, and only scans the disk on the first run or when over a limit.
func NewFileHaunter(name string, maxItems int, maxSize uint64, period time.Duration) *fileHaunter {
	return &fileHaunter{
		name:     name,
		period:   period,
		maxItems: maxItems,
		maxSize:  maxSize,
	}
}

type fileHaunter struct {
	name     string
	period   time.Duration
	maxItems int
	maxSize  uint64

	started    bool // only used by Scrub, which fscache runs under its lock
	totalSize  atomic.Uint64
	totalCount atomic.Int64
}

// AddWritten adds a finished file of the given size to the in-memory totals.
func (j *fileHaunter) AddWritten(size int64) {
	j.totalSize.Add(uint64(size))
	j.totalCount.Add(1)
}

func (j *fileHaunter) Next() time.Duration {
	return j.period
}

func (j *fileHaunter) overSize(size uint64) bool { return j.maxSize > 0 && size > j.maxSize }
func (j *fileHaunter) overItems(count int) bool  { return j.maxItems > 0 && count > j.maxItems }

func (j *fileHaunter) Scrub(c fscache.CacheAccessor) (keysToReap []string) {
	if j.started && !j.overSize(j.totalSize.Load()) && !j.overItems(int(j.totalCount.Load())) {
		return nil
	}
	j.started = true
	// Reset before reading sizes: a write that ends meanwhile is counted twice, never missed.
	j.totalSize.Store(0)
	j.totalCount.Store(0)

	var count int
	var size uint64
	var okFiles []haunterKV

	log.Trace("Running cache cleanup", "cache", j.name, "maxSize", humanize.Bytes(j.maxSize))
	c.EnumerateEntries(func(key string, e fscache.Entry) bool {
		fileInfo, err := c.Stat(e.Name())
		if err != nil {
			return true
		}

		if fileInfo.Size() == 0 && !e.InUse() {
			log.Trace("Removing invalid empty file", "file", e.Name())
			keysToReap = append(keysToReap, key)
			return true
		}

		count++
		size += uint64(fileInfo.Size())
		if !e.InUse() {
			okFiles = append(okFiles, haunterKV{key: key, info: fileInfo})
		}
		return true
	})

	sort.Slice(okFiles, func(i, j int) bool {
		iLastRead := okFiles[i].info.AccessTime()
		jLastRead := okFiles[j].info.AccessTime()

		return iLastRead.Before(jLastRead)
	})

	log.Trace("Current cache stats", "cache", j.name, "size", humanize.Bytes(size), "numItems", count)

	reapWhile := func(over func() bool) {
		for len(okFiles) > 0 && over() {
			oldest := okFiles[0]
			okFiles = okFiles[1:]
			count--
			size -= uint64(oldest.info.Size())
			keysToReap = append(keysToReap, oldest.key)
		}
	}

	// Free 10% below the limit, or a full cache would need a complete scan after every write.
	if j.overItems(count) {
		reapWhile(func() bool { return count > j.maxItems-j.maxItems/10 })
	}
	if j.overSize(size) {
		reapWhile(func() bool { return size > j.maxSize-j.maxSize/10 })
	}

	j.totalSize.Add(size)
	j.totalCount.Add(int64(count))

	if len(keysToReap) > 0 {
		log.Trace("Removing items from cache", "cache", j.name, "numItems", len(keysToReap))
	}
	return keysToReap
}
