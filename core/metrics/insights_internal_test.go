package metrics

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/metrics/insights"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("installedPackage", func() {
	BeforeEach(func() {
		conf.Update(func(c *conf.Options) { c.DataFolder = conf.NewDir(GinkgoT().TempDir()) })
	})

	It("returns empty when there's no .package file", func() {
		Expect(installedPackage()).To(BeEmpty())
	})

	It("reads the .package file from the data folder", func() {
		writePackageFile("deb")

		Expect(installedPackage()).To(Equal("deb"))
	})

	It("trims surrounding whitespace, as the msi packager writes a trailing newline", func() {
		writePackageFile("msi\n")

		Expect(installedPackage()).To(Equal("msi"))
	})

	It("ignores ND_PLATFORM", func() {
		GinkgoT().Setenv("ND_PLATFORM", "zimaos")

		Expect(installedPackage()).To(BeEmpty())
	})
})

var _ = Describe("hostingPlatform", func() {
	BeforeEach(func() {
		// Setenv registers the restore, then unset so an inherited value can't leak in
		GinkgoT().Setenv("ND_PLATFORM", "")
		Expect(os.Unsetenv("ND_PLATFORM")).To(Succeed())
	})

	It("returns empty when ND_PLATFORM is not set", func() {
		Expect(hostingPlatform()).To(BeEmpty())
	})

	It("reads ND_PLATFORM", func() {
		GinkgoT().Setenv("ND_PLATFORM", "zimaos")

		Expect(hostingPlatform()).To(Equal("zimaos"))
	})

	It("trims surrounding whitespace", func() {
		GinkgoT().Setenv("ND_PLATFORM", "  pikapods\n")

		Expect(hostingPlatform()).To(Equal("pikapods"))
	})
})

func writePackageFile(content string) {
	GinkgoHelper()
	path := filepath.Join(conf.Server().DataFolder.String(), ".package")
	Expect(os.WriteFile(path, []byte(content), 0600)).To(Succeed())
}

var _ = Describe("dbFileSize", func() {
	It("returns the size of the database file, ignoring DSN options", func() {
		path := filepath.Join(GinkgoT().TempDir(), "navidrome.db")
		Expect(os.WriteFile(path, make([]byte, 1234), 0600)).To(Succeed())

		Expect(dbFileSize(path + "?cache=shared&_journal_mode=WAL")).To(Equal(int64(1234)))
	})

	It("returns 0 for in-memory databases", func() {
		Expect(dbFileSize(":memory:")).To(BeZero())
	})

	It("returns 0 when the file does not exist", func() {
		Expect(dbFileSize(filepath.Join(GinkgoT().TempDir(), "missing.db"))).To(BeZero())
	})
})

type fakeBinary struct {
	available bool
	version   string
}

func (f fakeBinary) IsAvailable() bool                { return f.available }
func (f fakeBinary) Version(_ context.Context) string { return f.version }

var _ = Describe("insightsCollector.collect", func() {
	var ctx context.Context
	var ds model.DataStore

	BeforeEach(func() {
		ctx = request.WithUser(GinkgoT().Context(), model.User{IsAdmin: true})
		ds = persistence.New(db.Db())
		staticDataOnce = sync.Once{}
		DeferCleanup(func() { staticDataOnce = sync.Once{} })
	})

	collectWith := func(ff, mp fakeBinary) insights.Data {
		GinkgoHelper()
		c := &insightsCollector{ds: ds, ffmpeg: ff, mpv: mp}
		var data insights.Data
		Expect(json.Unmarshal(c.collect(ctx), &data)).To(Succeed())
		return data
	}
	collect := func() insights.Data {
		GinkgoHelper()
		return collectWith(fakeBinary{}, fakeBinary{})
	}

	It("sums missing files and total size across all libraries", func() {
		persistencetest.SetLibraries(ctx, ds, "/music1", "/music2")
		_, err := db.Db().ExecContext(ctx, "UPDATE library SET total_missing_files = id * 3, total_size = id * 1000")
		Expect(err).ToNot(HaveOccurred())

		data := collect()

		Expect(data.Library.MissingFiles).To(Equal(int64(9)))
		Expect(data.Library.TotalSize).To(Equal(int64(3000)))
	})

	It("reports the last scan durations in milliseconds", func() {
		Expect(ds.Property().Put(ctx, consts.LastFullScanDurationKey, "2m5.9s")).To(Succeed())
		Expect(ds.Property().Put(ctx, consts.LastQuickScanDurationKey, "1.25s")).To(Succeed())

		data := collect()

		Expect(data.Library.LastFullScanDuration).To(Equal(int64(125900)))
		Expect(data.Library.LastQuickScanDuration).To(Equal(int64(1250)))
	})

	It("leaves the scan durations empty when no scan finished", func() {
		data := collect()

		Expect(data.Library.LastFullScanDuration).To(BeZero())
		Expect(data.Library.LastQuickScanDuration).To(BeZero())
	})

	It("reports the size of the database file", func() {
		Expect(collect().DBSize).To(BeNumerically(">", 0))
	})

	It("reports the version of each available program", func() {
		data := collectWith(
			fakeBinary{available: true, version: "6.1.1-3ubuntu5"},
			fakeBinary{available: true, version: "v0.38.0-525-g1a2b3c"},
		)

		Expect(data.FFmpeg).To(Equal(insights.BinaryInfo{Available: true, Version: "6.1.1-3ubuntu5"}))
		Expect(data.MPV).To(Equal(insights.BinaryInfo{Available: true, Version: "v0.38.0-525-g1a2b3c"}))
	})

	It("caps the length of a version", func() {
		long := strings.Repeat("7", maxBinaryVersionLength+10)

		data := collectWith(fakeBinary{available: true, version: long}, fakeBinary{})

		Expect(data.FFmpeg.Version).To(Equal(long[:maxBinaryVersionLength]))
	})

	It("reports no version for programs that are not available", func() {
		data := collectWith(fakeBinary{version: "7.0"}, fakeBinary{version: "0.38.0"})

		Expect(data.FFmpeg).To(Equal(insights.BinaryInfo{}))
		Expect(data.MPV).To(Equal(insights.BinaryInfo{}))
	})
})
