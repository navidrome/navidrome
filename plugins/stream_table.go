package plugins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"slices"
	"sync"

	"github.com/navidrome/navidrome/plugins/streams"
)

const maxOpenStreams = 64

var (
	errUnknownStream   = errors.New("unknown stream handle")
	errTooManyStreams  = errors.New("too many open streams")
	errCallEnded       = errors.New("plugin call has ended")
	errPluginUnloaded  = errors.New("plugin is unloaded")
	errDuplicateStream = errors.New("stream handle returned more than once")
)

// streamTable holds the stream handles of one loaded plugin. One mutex guards the table and all its scopes,
// so scope state changes are linearized with registration and transfer.
type streamTable struct {
	mu     sync.Mutex
	next   uint32
	open   int
	scopes map[*callScope]struct{}
	closed bool
}

func newStreamTable() *streamTable {
	return &streamTable{scopes: map[*callScope]struct{}{}}
}

// callScope owns the handles of one plugin call. ctxErr is the call ctx's Err.
type callScope struct {
	table   *streamTable
	ctxErr  func() error
	closed  bool
	done    chan struct{} // closed once every stream of the scope is closed
	entries map[uint32]*streamBackend
	held    map[*streamBackend]struct{} // taken by host code, still closed with the scope
	lastErr error                       // only touched by the call's goroutine, through host functions
	length  kernelLength                // like lastErr
}

func (t *streamTable) newScope(ctx context.Context) (*callScope, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, errPluginUnloaded
	}
	s := &callScope{table: t, ctxErr: ctx.Err, done: make(chan struct{}), entries: map[uint32]*streamBackend{}}
	t.scopes[s] = struct{}{}
	return s, nil
}

// Close closes every live scope; it runs when the plugin unloads.
func (t *streamTable) Close() error {
	t.mu.Lock()
	t.closed = true
	scopes := slices.Collect(maps.Keys(t.scopes))
	t.mu.Unlock()
	for _, s := range scopes {
		s.close()
	}
	return nil
}

// checkOpenLocked checks ctx before the closed flag, so a cancel reports the same error whether or not its
// AfterFunc has closed the scope yet.
func (s *callScope) checkOpenLocked() error {
	if s.table.closed {
		return errPluginUnloaded
	}
	if err := s.ctxErr(); err != nil {
		return err
	}
	if s.closed {
		return errCallEnded
	}
	return nil
}

// registeredHook is for a stream value with a side effect that must wait until the stream holds a slot.
type registeredHook interface{ registered() error }

func (s *callScope) register(b *streamBackend) (uint32, error) {
	h, err := s.insert(b)
	if err != nil {
		_ = b.Close()
		return 0, err
	}
	if hook, ok := b.c.(registeredHook); ok {
		if err := hook.registered(); err != nil {
			s.Release(h)
			return 0, err
		}
	}
	return h, nil
}

func (s *callScope) insert(b *streamBackend) (uint32, error) {
	t := s.table
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := s.admitLocked(); err != nil {
		return 0, err
	}
	h := t.nextHandleLocked()
	s.entries[h] = b
	return h, nil
}

// admitLocked takes one of the table's open-stream slots for a new stream of the scope.
func (s *callScope) admitLocked() error {
	if err := s.checkOpenLocked(); err != nil {
		return err
	}
	if s.table.open >= maxOpenStreams {
		return errTooManyStreams
	}
	s.table.open++
	return nil
}

// nextHandleLocked wraps around after 2^31-1 and skips live handles. At most maxOpenStreams are live, so
// the loop ends.
func (t *streamTable) nextHandleLocked() uint32 {
	for {
		t.next = t.next%math.MaxInt32 + 1
		if !t.liveLocked(t.next) {
			return t.next
		}
	}
}

func (t *streamTable) liveLocked(h uint32) bool {
	for s := range t.scopes {
		if _, ok := s.entries[h]; ok {
			return true
		}
	}
	return false
}

func (s *callScope) lookup(h uint32, need streamRights) (*streamBackend, error) {
	s.table.mu.Lock()
	defer s.table.mu.Unlock()
	if err := s.checkOpenLocked(); err != nil {
		return nil, err
	}
	return s.entryLocked(h, need)
}

func (s *callScope) entryLocked(h uint32, need streamRights) (*streamBackend, error) {
	b, ok := s.entries[h]
	switch {
	case !ok:
		return nil, errUnknownStream
	case need&streamRead != 0 && b.rights&streamRead == 0:
		return nil, errStreamNotReadable
	case need&streamWrite != 0 && b.rights&streamWrite == 0:
		return nil, errStreamNotWritable
	}
	return b, nil
}

// take hands a stream to host code. It keeps its slot until its new owner closes it, or the scope closes.
func (s *callScope) take(h uint32, need streamRights) (*streamBackend, error) {
	s.table.mu.Lock()
	defer s.table.mu.Unlock()
	if err := s.checkOpenLocked(); err != nil {
		return nil, err
	}
	b, err := s.entryLocked(h, need)
	if err != nil {
		return nil, err
	}
	delete(s.entries, h)
	s.addHeldLocked(b)
	b.heldBy = s
	return b, nil
}

func (s *callScope) addHeldLocked(b *streamBackend) {
	if s.held == nil {
		s.held = map[*streamBackend]struct{}{}
	}
	s.held[b] = struct{}{}
}

func (s *callScope) releaseHeld(b *streamBackend) {
	s.table.mu.Lock()
	defer s.table.mu.Unlock()
	if _, ok := s.held[b]; ok {
		delete(s.held, b)
		s.table.open--
	}
}

func (s *callScope) detach(h uint32) (*streamBackend, error) {
	s.table.mu.Lock()
	defer s.table.mu.Unlock()
	if err := s.checkOpenLocked(); err != nil {
		return nil, err
	}
	b, err := s.entryLocked(h, 0)
	if err != nil {
		return nil, err
	}
	delete(s.entries, h)
	s.table.open--
	return b, nil
}

// transfer moves the handles out of the scope to the host caller, all or nothing.
func (s *callScope) transfer(handles ...uint32) ([]any, error) {
	t := s.table
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := s.checkOpenLocked(); err != nil {
		return nil, err
	}
	seen := make(map[uint32]bool, len(handles))
	for _, h := range handles {
		if seen[h] {
			return nil, errDuplicateStream
		}
		seen[h] = true
		if _, ok := s.entries[h]; !ok {
			return nil, fmt.Errorf("%w: %d", errUnknownStream, h)
		}
	}
	values := make([]any, len(handles))
	for i, h := range handles {
		values[i] = s.entries[h].transferValue()
		delete(s.entries, h)
		t.open--
	}
	return values, nil
}

// close returns only after every stream of the scope is closed, even when another caller started closing it.
func (s *callScope) close() {
	t := s.table
	t.mu.Lock()
	if s.closed {
		t.mu.Unlock()
		<-s.done
		return
	}
	s.closed = true
	backends := slices.AppendSeq(slices.Collect(maps.Values(s.entries)), maps.Keys(s.held))
	t.open -= len(backends)
	s.entries, s.held = nil, nil
	t.mu.Unlock()

	for _, b := range backends {
		_ = b.Close()
	}

	t.mu.Lock()
	delete(t.scopes, s)
	t.mu.Unlock()
	close(s.done)
}

type parentCtxKey struct{}

// withCallScope stores s, and parent (the call's ctx before Extism wraps it) for detachedCtx.
func withCallScope(ctx, parent context.Context, s *callScope) context.Context {
	return context.WithValue(streams.WithStreams(ctx, s), parentCtxKey{}, parent)
}

func callScopeFrom(ctx context.Context) *callScope {
	cs, _ := streams.From(ctx).(*callScope)
	return cs
}

// detachedCtx returns a ctx for work that outlives the call, from a ctx built by withCallScope. It never derives
// from the host-function ctx, which holds the plugin instance and would keep it alive.
func detachedCtx(ctx context.Context) context.Context {
	return context.WithoutCancel(ctx.Value(parentCtxKey{}).(context.Context))
}

func (s *callScope) RegisterReader(rc io.ReadCloser) (uint32, error) {
	return s.register(newReadStream(rc))
}

func (s *callScope) RegisterWriter(wc io.WriteCloser) (uint32, error) {
	return s.register(newWriteStream(wc))
}

func (s *callScope) TakeReader(h uint32) (io.ReadCloser, error) {
	b, err := s.take(h, streamRead)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (s *callScope) TakeWriter(h uint32) (io.WriteCloser, error) {
	b, err := s.take(h, streamWrite)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// hold counts c as an open stream and closes it when the call ends, unless release ran first.
func (s *callScope) hold(c io.Closer) (release func(), err error) {
	b := &streamBackend{c: c}
	s.table.mu.Lock()
	err = s.admitLocked()
	if err == nil {
		s.addHeldLocked(b)
	}
	s.table.mu.Unlock()
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	return func() { s.releaseHeld(b) }, nil
}

func (s *callScope) Release(h uint32) {
	if b, err := s.detach(h); err == nil {
		_ = b.Close()
	}
}

type streamRights uint8

const (
	streamRead streamRights = 1 << iota
	streamWrite
)

// maxEmptyReads bounds how often a Read may return (0, nil); io.Copy would otherwise loop forever.
const maxEmptyReads = 100

var (
	errStreamNotReadable = errors.New("stream is not readable")
	errStreamNotWritable = errors.New("stream is not writable")
)

// streamBackend is what a handle points to. It keeps an error that arrived together with data, so every later
// consumer (plugin reads, stream_copy, host code after transfer) still sees it.
type streamBackend struct {
	r      io.Reader
	w      io.Writer
	c      io.Closer
	rights streamRights

	mu       sync.Mutex
	retained error
	eof      bool

	closeOnce sync.Once
	closeErr  error
	heldBy    *callScope // set when host code takes the stream, cleared once it is closed
}

func newReadStream(rc io.ReadCloser) *streamBackend {
	return &streamBackend{r: rc, c: rc, rights: streamRead}
}

func newWriteStream(wc io.WriteCloser) *streamBackend {
	return &streamBackend{w: wc, c: wc, rights: streamWrite}
}

func newBufferStream() *streamBackend {
	b := &bufferStream{}
	return &streamBackend{r: b, w: b, c: b, rights: streamRead | streamWrite}
}

// bufferStream is a stream a plugin creates: writes append and reads consume. The mutex is there because the
// host may close it (call end, aborted request) while another goroutine reads it.
type bufferStream struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	closed bool
}

func (b *bufferStream) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, os.ErrClosed
	}
	return b.buf.Read(p)
}

func (b *bufferStream) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, os.ErrClosed
	}
	return b.buf.Write(p)
}

func (b *bufferStream) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed, b.buf = true, bytes.Buffer{}
	return nil
}

func (b *streamBackend) Read(p []byte) (int, error) {
	if err := b.readErr(); err != nil {
		return 0, err
	}
	if b.r == nil {
		return 0, errStreamNotReadable
	}
	if len(p) == 0 {
		return 0, nil
	}
	for range maxEmptyReads {
		n, err := b.r.Read(p)
		if errors.Is(err, io.EOF) {
			b.setEOF(true)
			if n > 0 {
				return n, nil
			}
			return 0, io.EOF
		}
		if err != nil {
			b.retain(err)
			if n > 0 {
				return n, nil
			}
			return 0, err
		}
		if n > 0 {
			return n, nil
		}
	}
	b.retain(io.ErrNoProgress)
	return 0, io.ErrNoProgress
}

func (b *streamBackend) Write(p []byte) (int, error) {
	if err := b.retainedErr(); err != nil {
		return 0, err
	}
	if b.w == nil {
		return 0, errStreamNotWritable
	}
	n, err := b.w.Write(p)
	if n > 0 && b.r != nil {
		b.setEOF(false) // a buffer has data to read again
	}
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		b.retain(err)
	}
	return n, err
}

func (b *streamBackend) Close() error {
	b.closeOnce.Do(func() {
		b.closeErr = b.c.Close()
		// A writer may accept every byte and still fail; the caller saw a full count, so Close reports it.
		if b.closeErr == nil && b.w != nil {
			b.closeErr = b.retainedErr()
		}
		if b.heldBy != nil {
			b.heldBy.releaseHeld(b)
			b.heldBy = nil
		}
	})
	return b.closeErr
}

// transferValue is what host code gets when a plugin returns this stream: the original value keeps abilities
// like io.Seeker, unless a retained error would be lost with it.
func (b *streamBackend) transferValue() any {
	if b.retainedErr() != nil {
		return b
	}
	return b.c
}

func (b *streamBackend) retain(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.retained == nil {
		b.retained = err
	}
}

func (b *streamBackend) setEOF(eof bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.eof = eof
}

func (b *streamBackend) readErr() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.eof {
		return io.EOF
	}
	return b.retained
}

func (b *streamBackend) retainedErr() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.retained
}
