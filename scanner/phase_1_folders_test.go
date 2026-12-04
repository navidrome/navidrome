package scanner_test

import (
	"context"
	"io/fs"
	"testing/fstest"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/artwork"
	"github.com/navidrome/navidrome/core/metrics"
	"github.com/navidrome/navidrome/core/playlists"
	"github.com/navidrome/navidrome/core/storage/storagetest"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	"github.com/navidrome/navidrome/scanner"
	"github.com/navidrome/navidrome/server/events"
	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("phaseFolders import decision", func() {
	const taxman = "The Beatles/Revolver/01 - Taxman.mp3"
	var ctx context.Context
	var ds model.DataStore
	var s model.Scanner
	var fsys storagetest.FakeFS
	var findByPath func(string) (*model.MediaFile, error)

	runScanner := func(fullScan bool) error {
		_, err := s.ScanAll(ctx, fullScan)
		return err
	}

	BeforeEach(func() {
		tests.SkipOnWindows("path separator bug (#TBD-path-sep-scanner)")
		ctx = request.WithUser(GinkgoT().Context(), model.User{ID: "123", IsAdmin: true})
		conf.Update(func(c *conf.Options) { c.DevExternalScanner = false })

		ds = persistence.New(db.Db())
		Expect(ds.User().Put(ctx, &model.User{
			ID: "123", UserName: "admin", Name: "Admin User", IsAdmin: true, NewPassword: "password",
		})).To(Succeed())
		persistencetest.SetLibraries(ctx, ds, "fake:///music")
		s = scanner.New(ctx, ds, events.NoopBroker(),
			playlists.NewPlaylists(ds, artwork.NewUploader(ds)), metrics.NewNoopInstance())
		Expect(ds.Library().Put(ctx, &model.Library{ID: 1, Name: "Fake Library", Path: "fake:///music"})).To(Succeed())

		revolver := template(_t{"artist": "The Beatles", "album": "Revolver", "year": 1966})
		fsys = createFS(fstest.MapFS{
			taxman: revolver(track(1, "Taxman")),
			"The Beatles/Revolver/02 - Eleanor Rigby.mp3": revolver(track(2, "Eleanor Rigby")),
		})
		Expect(runScanner(true)).To(Succeed())
		findByPath = createFindByPath(ctx, ds)
	})

	It("re-imports a file that grew without changing its modtime", func() {
		// A file indexed while still being copied, then completed by a copy that
		// preserves the source mtime (rsync -a, cp -p)
		origModTime := fsys.MapFS[taxman].ModTime
		fsys.UpdateTags(taxman, _t{"comment": "rest of the file"}, origModTime)
		newSize := int64(len(fsys.MapFS[taxman].Data))

		Expect(runScanner(false)).To(Succeed())
		mf, _ := findByPath(taxman)
		Expect(mf.Size).To(Equal(newSize))
	})

	It("does not re-import a symlinked file just because the link size differs from its target", func() {
		conf.Update(func(c *conf.Options) { c.Scanner.FollowSymlinks = true })
		linkPath := "The Beatles/Revolver/03 - Taxman (link).mp3"
		fsys.Add(linkPath, &fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte("01 - Taxman.mp3"), ModTime: time.Now().Add(-time.Hour)})
		Expect(runScanner(false)).To(Succeed())
		link, err := findByPath(linkPath)
		Expect(err).ToNot(HaveOccurred())
		Expect(link.Size).To(Equal(int64(len(fsys.MapFS[taxman].Data))))

		// Change the target's content and size, keeping its mtime, so only the size check can see it
		origModTime := fsys.MapFS[taxman].ModTime
		fsys.UpdateTags(taxman, _t{"title": "Taxman (remaster)"}, origModTime)

		Expect(runScanner(false)).To(Succeed())
		mf, _ := findByPath(taxman)
		Expect(mf.Title).To(Equal("Taxman (remaster)"))
		link, _ = findByPath(linkPath)
		Expect(link.Title).To(Equal("Taxman"))
	})
})
