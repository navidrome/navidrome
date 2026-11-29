package metrics

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/ffmpeg"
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

var _ = DescribeTable("ffmpegMajorVersion",
	func(version, expected string) {
		Expect(ffmpegMajorVersion(version)).To(Equal(expected))
	},
	Entry("release", "7.1.1", "7"),
	Entry("release tag with n prefix", "n7.0.2", "7"),
	Entry("distro build", "6.1.1-3ubuntu5", "6"),
	Entry("major only", "8", "8"),
	Entry("major with distro suffix", "5-static", "5"),
	Entry("git build", "N-113000-gabcdef", "other"),
	Entry("date-stamped build", "2023-08-07-git-d295b6b693", "other"),
	Entry("unknown", "N/A", "other"),
)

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

type fakeFFmpeg struct {
	ffmpeg.FFmpeg
	available bool
	version   string
}

func (f fakeFFmpeg) IsAvailable() bool                { return f.available }
func (f fakeFFmpeg) Version(_ context.Context) string { return f.version }

var _ = Describe("insightsCollector.collect", func() {
	var ctx context.Context
	var ds model.DataStore

	BeforeEach(func() {
		ctx = request.WithUser(GinkgoT().Context(), model.User{IsAdmin: true})
		ds = persistence.New(db.Db())
		staticDataOnce = sync.Once{}
		DeferCleanup(func() { staticDataOnce = sync.Once{} })
	})

	collect := func(ff ffmpeg.FFmpeg) insights.Data {
		GinkgoHelper()
		c := &insightsCollector{ds: ds, ffmpeg: ff}
		var data insights.Data
		Expect(json.Unmarshal(c.collect(ctx), &data)).To(Succeed())
		return data
	}

	It("sums missing files and total size across all libraries", func() {
		persistencetest.SetLibraries(ctx, ds, "/music1", "/music2")
		_, err := db.Db().ExecContext(ctx, "UPDATE library SET total_missing_files = id * 3, total_size = id * 1000")
		Expect(err).ToNot(HaveOccurred())

		data := collect(fakeFFmpeg{})

		Expect(data.Library.MissingFiles).To(Equal(int64(9)))
		Expect(data.Library.TotalSize).To(Equal(int64(3000)))
	})

	It("reports the last full scan duration in seconds", func() {
		Expect(ds.Property().Put(ctx, consts.LastFullScanDurationKey, "2m5.9s")).To(Succeed())

		Expect(collect(fakeFFmpeg{}).Library.LastFullScanDuration).To(Equal(int64(125)))
	})

	It("leaves the last full scan duration empty when no full scan finished", func() {
		Expect(collect(fakeFFmpeg{}).Library.LastFullScanDuration).To(BeZero())
	})

	It("reports the size of the database file", func() {
		Expect(collect(fakeFFmpeg{}).DBSize).To(BeNumerically(">", 0))
	})

	It("reports the ffmpeg major version when ffmpeg is available", func() {
		data := collect(fakeFFmpeg{available: true, version: "6.1.1-3ubuntu5"})

		Expect(data.FFmpeg.Available).To(BeTrue())
		Expect(data.FFmpeg.Version).To(Equal("6"))
	})

	It("reports no ffmpeg version when ffmpeg is not available", func() {
		data := collect(fakeFFmpeg{available: false, version: "7.0"})

		Expect(data.FFmpeg.Available).To(BeFalse())
		Expect(data.FFmpeg.Version).To(BeEmpty())
	})
})
