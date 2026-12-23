package scheduler

import (
	"log/slog"

	"github.com/navidrome/navidrome/log"
)

type logger struct{}

func (l *logger) Info(msg string, keysAndValues ...any) {
	log.Trace("Scheduler: "+msg, keysAndValues...)
}

func (l *logger) Error(err error, msg string, keysAndValues ...any) {
	slog.Error("Scheduler: "+msg, append(keysAndValues, "error", err)...)
}
