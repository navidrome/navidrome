package tests

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/navidrome/navidrome/conf"
	_ "github.com/navidrome/navidrome/conf/mime" // registers mime_types.yaml, so tests see the same image types as the server
	"github.com/navidrome/navidrome/log"
)

var (
	once    sync.Once
	appPath string
)

func Init(t testing.TB, skipOnShort bool) {
	t.Helper()
	if skipOnShort && testing.Short() {
		t.Skip("skipping test in short mode.")
	}
	once.Do(func() {
		_, file, _, _ := runtime.Caller(0)
		appPath, _ = filepath.Abs(filepath.Join(filepath.Dir(file), ".."))
		confPath := filepath.Join(appPath, "tests", "navidrome-test.toml")
		println("Loading test configuration file from " + confPath)
		conf.LoadFromFile(confPath)

		noLog := os.Getenv("NOLOG")
		if noLog != "" {
			log.SetLevel(slog.LevelError)
		}
	})
	t.Chdir(appPath)
}
