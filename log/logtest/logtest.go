// Package logtest captures the entries logged during a spec.
package logtest

import (
	"context"
	"log/slog"
	"slices"
	"sync"

	"github.com/navidrome/navidrome/log"
	"github.com/onsi/ginkgo/v2"
)

// Entry is a log entry as the output receives it, with its values already formatted and redacted.
type Entry struct {
	Level   slog.Level
	Message string
	Attrs   map[string]any
}

// Entries holds what was logged since Capture.
type Entries struct {
	mu   sync.Mutex
	list []Entry
}

// Capture collects the entries at the given level or above, instead of printing them, until the spec ends.
func Capture(level slog.Level) *Entries {
	prevLogger, prevLevel := slog.Default(), log.CurrentLevel()
	entries := &Entries{}
	slog.SetDefault(slog.New(log.NewHandler(handler{entries: entries})))
	log.SetLevel(level)
	ginkgo.DeferCleanup(func() {
		slog.SetDefault(prevLogger)
		log.SetLevel(prevLevel)
	})
	return entries
}

// All returns the captured entries, oldest first.
func (e *Entries) All() []Entry {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.list)
}

// Last returns the newest entry, or nil if nothing was logged.
func (e *Entries) Last() *Entry {
	all := e.All()
	if len(all) == 0 {
		return nil
	}
	return &all[len(all)-1]
}

type handler struct {
	entries *Entries
	attrs   []slog.Attr
}

func (h handler) Enabled(context.Context, slog.Level) bool { return true }

func (h handler) Handle(_ context.Context, r slog.Record) error {
	entry := Entry{Level: r.Level, Message: r.Message, Attrs: map[string]any{}}
	for _, a := range h.attrs {
		entry.Attrs[a.Key] = a.Value.Any()
	}
	r.Attrs(func(a slog.Attr) bool {
		entry.Attrs[a.Key] = a.Value.Any()
		return true
	})
	h.entries.mu.Lock()
	defer h.entries.mu.Unlock()
	h.entries.list = append(h.entries.list, entry)
	return nil
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.attrs = slices.Concat(h.attrs, attrs)
	return h
}

func (h handler) WithGroup(string) slog.Handler { return h }
