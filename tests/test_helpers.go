package tests

import (
	"context"
	"os"
	"path/filepath"
	"runtime"

	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// SkipOnWindows marks the current spec (or surrounding BeforeEach) as skipped
// when running on Windows. The reason is included in the Ginkgo output so the
// backlog of Windows-skipped tests stays auditable.
func SkipOnWindows(reason string) {
	if runtime.GOOS == "windows" {
		ginkgo.Skip("not supported on Windows: " + reason)
	}
}

type testingT interface {
	TempDir() string
}

func TempFileName(t testingT, prefix, suffix string) string {
	return filepath.Join(t.TempDir(), prefix+id.NewRandom()+suffix)
}

// TempFile creates an empty file in t.TempDir() and returns the closed handle.
// The handle is returned for backward compatibility, but is already closed so
// callers don't need to. On Windows, leaving the handle open would hold a file
// lock and block Ginkgo's TempDir cleanup.
func TempFile(t testingT, prefix, suffix string) (*os.File, string, error) {
	name := TempFileName(t, prefix, suffix)
	f, err := os.Create(name)
	if err != nil {
		return nil, name, err
	}
	if cerr := f.Close(); cerr != nil {
		return f, name, cerr
	}
	return f, name, nil
}

// ClearDB deletes all tables and data from the database
// https://stackoverflow.com/questions/525512/drop-all-tables-command
func ClearDB(ctx context.Context) error {
	_, err := db.Db().ExecContext(ctx, `
			PRAGMA writable_schema = 1;
			DELETE FROM sqlite_master;
			PRAGMA writable_schema = 0;
			VACUUM;
			PRAGMA integrity_check;
		`)
	return err
}

func MustParseArtworkID(id string) model.ArtworkID {
	ginkgo.GinkgoHelper()
	artID, err := model.ParseArtworkID(id)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	return artID
}
