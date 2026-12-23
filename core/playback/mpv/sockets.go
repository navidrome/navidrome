//go:build !windows

package mpv

import (
	"log/slog"
	"os"

	"github.com/navidrome/navidrome/utils"
)

func socketName(prefix, suffix string) string {
	return utils.TempFileName(prefix, suffix)
}

func removeSocket(socketName string) {
	slog.Debug("Removing socketfile", "socketfile", socketName)
	err := os.Remove(socketName)
	if err != nil {
		slog.Error("Error cleaning up socketfile", "socketfile", socketName, "error", err)
	}
}
