package scanner_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/mattn/go-sqlite3"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/artwork"
	"github.com/navidrome/navidrome/core/metrics"
	"github.com/navidrome/navidrome/core/playlists"
	"github.com/navidrome/navidrome/core/storage/storagetest"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	"github.com/navidrome/navidrome/scanner"
	"github.com/navidrome/navidrome/server/events"
	"github.com/navidrome/navidrome/tests"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// Easy aliases for the storagetest package
type _t = map[string]any

var template = storagetest.Template
var track = storagetest.Track

func createFS(files fstest.MapFS) storagetest.FakeFS {
	fs := storagetest.FakeFS{}
	fs.SetFiles(files)
	storagetest.Register("fake", &fs)
	return fs
}

var _ = Describe("Scanner", func() {
	var ctx context.Context
	var lib model.Library
	var ds model.DataStore
	var spy *scannerSpy
	var s model.Scanner

	BeforeEach(func() {
		ctx = request.WithUser(GinkgoT().Context(), model.User{ID: "123", IsAdmin: true})
		conf.Update(func(c *conf.Options) { c.DevExternalScanner = false })

		spy = &scannerSpy{}
		ds = persistencetest.Overlay(persistence.New(db.Db()), func(ds model.DataStore) model.DataStore {
			return &scannerSpyDS{DataStore: ds, spy: spy}
		})

		// Create the admin user in the database to match the context
		adminUser := model.User{
			ID:          "123",
			UserName:    "admin",
			Name:        "Admin User",
			IsAdmin:     true,
			NewPassword: "password",
		}
		Expect(ds.User().Put(ctx, &adminUser)).To(Succeed())
		persistencetest.SetLibraries(ctx, ds, "fake:///music")

		s = scanner.New(ctx, ds, events.NoopBroker(),
			playlists.NewPlaylists(ds, artwork.NewUploader(ds)), metrics.NewNoopInstance())

		lib = model.Library{ID: 1, Name: "Fake Library", Path: "fake:///music"}
		Expect(ds.Library().Put(ctx, &lib)).To(Succeed())
	})

	runScanner := func(ctx context.Context, fullScan bool) error {
		_, err := s.ScanAll(ctx, fullScan)
		return err
	}

	// Stands in for the artwork worker: drains the queue and records every item as resolved,
	// so a later scan can only queue genuine reprocessing.
	resolveQueuedArtwork := func() []model.ArtworkQueueItem {
		GinkgoHelper()
		queued, err := ds.ArtworkQueue().DequeueBatch(ctx, 1000)
		Expect(err).ToNot(HaveOccurred())
		for _, it := range queued {
			Expect(ds.Artwork().PutItemArtwork(ctx, &model.ItemArtwork{
				ItemKind: it.ItemKind, ItemID: it.ItemID, ImageType: it.ImageType,
				Hash: "resolved", Source: "embedded", UpdatedAt: time.Now(),
			})).To(Succeed())
			Expect(ds.ArtworkQueue().DeleteIfUnchanged(ctx, it.ItemKind, it.ItemID, it.ImageType, it.RetryAt)).To(Succeed())
		}
		return queued
	}

	// queueTrackBackdated queues a track's artwork as a worker would have dequeued it before a
	// scan, returning the retry_at that worker holds.
	queueTrackBackdated := func(trackID string) time.Time {
		GinkgoHelper()
		queue := ds.ArtworkQueue()
		Expect(queue.Enqueue(ctx, model.ArtworkQueueItem{ItemKind: "mf", ItemID: trackID,
			ImageType: model.ImageTypePrimary, Priority: model.ArtworkPriorityBump})).To(Succeed())
		// Backdated, so the scan's reset cannot reuse this retry_at within one coarse Windows clock tick.
		_, err := sqlb.Expr("UPDATE artwork_queue SET retry_at = ? WHERE item_kind = 'mf' AND item_id = ?", time.Now().Add(-time.Hour), trackID).Exec(ctx, db.Db())
		Expect(err).ToNot(HaveOccurred())
		seen, err := queue.Get(ctx, model.KindMediaFileArtwork, trackID, model.ImageTypePrimary)
		Expect(err).ToNot(HaveOccurred())
		return seen.RetryAt
	}

	// expectQueuedTrackSurvivesStaleSettle settles the track as a worker that dequeued before the scan would.
	expectQueuedTrackSurvivesStaleSettle := func(trackID string, seenRetryAt time.Time) {
		GinkgoHelper()
		queue := ds.ArtworkQueue()
		Expect(queue.DeleteIfUnchanged(ctx, "mf", trackID, model.ImageTypePrimary, seenRetryAt)).To(Succeed())
		_, err := queue.Get(ctx, model.KindMediaFileArtwork, trackID, model.ImageTypePrimary)
		Expect(err).ToNot(HaveOccurred(), "the row must survive the stale settle")
	}

	Context("Simple library, 'artis/album/track - title.mp3'", func() {
		var help, revolver func(...map[string]any) *fstest.MapFile
		var fsys storagetest.FakeFS
		BeforeEach(func() {
			revolver = template(_t{"albumartist": "The Beatles", "album": "Revolver", "year": 1966})
			help = template(_t{"albumartist": "The Beatles", "album": "Help!", "year": 1965})
			fsys = createFS(fstest.MapFS{
				"The Beatles/Revolver/01 - Taxman.mp3":                         revolver(track(1, "Taxman")),
				"The Beatles/Revolver/02 - Eleanor Rigby.mp3":                  revolver(track(2, "Eleanor Rigby")),
				"The Beatles/Revolver/03 - I'm Only Sleeping.mp3":              revolver(track(3, "I'm Only Sleeping")),
				"The Beatles/Revolver/04 - Love You To.mp3":                    revolver(track(4, "Love You To")),
				"The Beatles/Help!/01 - Help!.mp3":                             help(track(1, "Help!")),
				"The Beatles/Help!/02 - The Night Before.mp3":                  help(track(2, "The Night Before")),
				"The Beatles/Help!/03 - You've Got to Hide Your Love Away.mp3": help(track(3, "You've Got to Hide Your Love Away")),
			})
		})
		When("it is the first scan", func() {
			It("should import all folders, mediafiles and albums", func() {
				Expect(runScanner(ctx, true)).To(Succeed())

				folders, _ := ds.Folder().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"library_id": lib.ID}})
				paths := slice.Map(folders, func(f model.Folder) string { return f.Name })
				Expect(paths).To(ConsistOf(".", "The Beatles", "Revolver", "Help!"))

				mfs, _ := ds.MediaFile().GetAll(ctx)
				titles := slice.Map(mfs, func(f model.MediaFile) string { return f.Title })
				Expect(titles).To(ConsistOf(
					"Taxman", "Eleanor Rigby", "I'm Only Sleeping", "Love You To",
					"Help!", "The Night Before", "You've Got to Hide Your Love Away",
				))

				albums, _ := ds.Album().GetAll(ctx, model.QueryOptions{Sort: "name"})
				Expect(albums).To(HaveLen(2))
				Expect(albums[0]).To(SatisfyAll(
					HaveField("Name", Equal("Help!")),
					HaveField("SongCount", Equal(3)),
				))
				Expect(albums[1]).To(SatisfyAll(
					HaveField("Name", Equal("Revolver")),
					HaveField("SongCount", Equal(4)),
				))
			})
			It("should enqueue artwork resolution for the scanned albums and artists", func() {
				Expect(runScanner(ctx, true)).To(Succeed())

				albums, _ := ds.Album().GetAll(ctx)
				artists, _ := ds.Artist().GetAll(ctx, model.QueryOptions{Filters: sqlb.NotEq{"name": consts.UnknownArtist}})
				queued, err := ds.ArtworkQueue().DequeueBatch(ctx, 1000)
				Expect(err).ToNot(HaveOccurred())

				for _, al := range albums {
					Expect(queued).To(ContainElement(SatisfyAll(
						HaveField("ItemKind", "al"),
						HaveField("ItemID", al.ID),
						HaveField("Priority", model.ArtworkPriorityScan),
					)))
				}
				for _, ar := range artists {
					Expect(queued).To(ContainElement(SatisfyAll(
						HaveField("ItemKind", "ar"),
						HaveField("ItemID", ar.ID),
						HaveField("Priority", model.ArtworkPriorityScan),
					)))
				}
			})
			It("should not re-enqueue already resolved artwork on a repeat full scan", func() {
				Expect(runScanner(ctx, true)).To(Succeed())

				Expect(resolveQueuedArtwork()).ToNot(BeEmpty())

				Expect(runScanner(ctx, true)).To(Succeed())

				requeued, err := ds.ArtworkQueue().DequeueBatch(ctx, 1000)
				Expect(err).ToNot(HaveOccurred())
				Expect(requeued).To(BeEmpty())
			})
		})
		When("a file was changed", func() {
			It("should update the media_file", func() {
				Expect(runScanner(ctx, true)).To(Succeed())

				mf, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"title": "Help!"}})
				Expect(err).ToNot(HaveOccurred())
				Expect(mf[0].Tags).ToNot(HaveKey("barcode"))

				fsys.UpdateTags("The Beatles/Help!/01 - Help!.mp3", _t{"barcode": "123"})
				Expect(runScanner(ctx, true)).To(Succeed())

				mf, err = ds.MediaFile().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"title": "Help!"}})
				Expect(err).ToNot(HaveOccurred())
				Expect(mf[0].Tags).To(HaveKeyWithValue(model.TagName("barcode"), []string{"123"}))
			})

			It("should re-enqueue the album artwork even though it already resolved", func() {
				Expect(runScanner(ctx, true)).To(Succeed())

				resolveQueuedArtwork()

				fsys.UpdateTags("The Beatles/Help!/01 - Help!.mp3", _t{"producer": "George Martin"})
				Expect(runScanner(ctx, false)).To(Succeed())

				albums, err := ds.Album().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"album.name": "Help!"}})
				Expect(err).ToNot(HaveOccurred())
				requeued, err := ds.ArtworkQueue().DequeueBatch(ctx, 1000)
				Expect(err).ToNot(HaveOccurred())
				Expect(requeued).To(ContainElement(SatisfyAll(
					HaveField("ItemKind", "al"),
					HaveField("ItemID", albums[0].ID),
				)))
			})

			It("should update the album", func() {
				tests.SkipOnWindows("coarse clock can give the album the last scan time, so the quick scan skips its refresh (#6342)")
				Expect(runScanner(ctx, true)).To(Succeed())

				albums, err := ds.Album().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"album.name": "Help!"}})
				Expect(err).ToNot(HaveOccurred())
				Expect(albums).ToNot(BeEmpty())
				Expect(albums[0].Participants.First(model.RoleProducer).Name).To(BeEmpty())
				Expect(albums[0].SongCount).To(Equal(3))

				fsys.UpdateTags("The Beatles/Help!/01 - Help!.mp3", _t{"producer": "George Martin"})
				Expect(runScanner(ctx, false)).To(Succeed())

				albums, err = ds.Album().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"album.name": "Help!"}})
				Expect(err).ToNot(HaveOccurred())
				Expect(albums[0].Participants.First(model.RoleProducer).Name).To(Equal("George Martin"))
				Expect(albums[0].SongCount).To(Equal(3))
			})

			It("invalidates the media_file artwork state so new embedded art is picked up lazily", func() {
				Expect(runScanner(ctx, true)).To(Succeed())

				mf, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"title": "Help!"}})
				Expect(err).ToNot(HaveOccurred())
				Expect(mf).ToNot(BeEmpty())
				trackID := mf[0].ID

				Expect(ds.Artwork().PutItemArtwork(ctx, &model.ItemArtwork{
					ItemKind: "mf", ItemID: trackID, ImageType: model.ImageTypePrimary,
					Source: "embedded", Hash: "stalehash",
				})).To(Succeed())

				fsys.UpdateTags("The Beatles/Help!/01 - Help!.mp3", _t{"comment": "reimport"})
				Expect(runScanner(ctx, true)).To(Succeed())

				_, err = ds.Artwork().GetItemArtwork(ctx, model.KindMediaFileArtwork, trackID, model.ImageTypePrimary)
				Expect(err).To(MatchError(model.ErrNotFound))
			})

			It("restarts a queued track, so a worker mid-resolve cannot settle it for the old file", func() {
				Expect(runScanner(ctx, true)).To(Succeed())

				mf, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"title": "Help!"}})
				Expect(err).ToNot(HaveOccurred())
				Expect(mf).ToNot(BeEmpty())
				trackID := mf[0].ID

				seenRetryAt := queueTrackBackdated(trackID)

				fsys.UpdateTags("The Beatles/Help!/01 - Help!.mp3", _t{"comment": "reimport"})
				Expect(runScanner(ctx, false)).To(Succeed())

				expectQueuedTrackSurvivesStaleSettle(trackID, seenRetryAt)
			})
		})
	})

	Context("Library with image files", func() {
		var fsys storagetest.FakeFS
		image := func(data string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(data)} }

		albumID := func(name string) string {
			GinkgoHelper()
			albums, err := ds.Album().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"album.name": name}})
			Expect(err).ToNot(HaveOccurred())
			Expect(albums).To(HaveLen(1))
			return albums[0].ID
		}
		artistID := func(name string) string {
			GinkgoHelper()
			artists, err := ds.Artist().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"artist.name": name}})
			Expect(err).ToNot(HaveOccurred())
			Expect(artists).To(HaveLen(1))
			return artists[0].ID
		}
		queuedItems := func() []model.ArtworkQueueItem {
			GinkgoHelper()
			queued, err := ds.ArtworkQueue().DequeueBatch(ctx, 1000)
			Expect(err).ToNot(HaveOccurred())
			return queued
		}
		queueItemFor := func(kind, id string) OmegaMatcher {
			return ContainElement(SatisfyAll(
				HaveField("ItemKind", kind),
				HaveField("ItemID", id),
				HaveField("Priority", model.ArtworkPriorityScan),
			))
		}

		BeforeEach(func() {
			revolver := template(_t{"albumartist": "The Beatles", "album": "Revolver", "year": 1966})
			wall := template(_t{"albumartist": "Pink Floyd", "album": "The Wall", "year": 1979})
			fsys = createFS(fstest.MapFS{
				"The Beatles/artist.jpg":                        image("beatles-artist-v1"),
				"The Beatles/Revolver/cover.jpg":                image("revolver-cover-v1"),
				"The Beatles/Revolver/01 - Taxman.mp3":          revolver(track(1, "Taxman")),
				"Pink Floyd/The Wall/cover.jpg":                 image("wall-cover-v1"),
				"Pink Floyd/The Wall/CD1/01 - In the Flesh.mp3": wall(track(1, "In the Flesh?")),
				"Pink Floyd/The Wall/CD2/01 - Hey You.mp3":      wall(track(1, "Hey You")),
			})
			Expect(runScanner(ctx, true)).To(Succeed())
			resolveQueuedArtwork()
		})

		It("re-enqueues only the album whose cover was replaced in place", func() {
			fsys.Add("The Beatles/Revolver/cover.jpg", image("revolver-cover-v2"))

			Expect(runScanner(ctx, false)).To(Succeed())

			queued := queuedItems()
			Expect(queued).To(queueItemFor("al", albumID("Revolver")))
			Expect(queued).ToNot(ContainElement(HaveField("ItemID", albumID("The Wall"))))
			Expect(queued).ToNot(ContainElement(HaveField("ItemKind", "ar")))
		})

		It("re-enqueues the album when the cover above its disc folders changes", func() {
			fsys.Add("Pink Floyd/The Wall/cover.jpg", image("wall-cover-v2"))

			Expect(runScanner(ctx, false)).To(Succeed())

			Expect(queuedItems()).To(queueItemFor("al", albumID("The Wall")))
		})

		It("re-enqueues the album when its cover is removed", func() {
			fsys.Remove("The Beatles/Revolver/cover.jpg")

			Expect(runScanner(ctx, false)).To(Succeed())

			Expect(queuedItems()).To(queueItemFor("al", albumID("Revolver")))
		})

		It("enqueues the artist when an artist image is added to their folder", func() {
			fsys.Add("Pink Floyd/artist.jpg", image("floyd-artist-v1"))

			Expect(runScanner(ctx, false)).To(Succeed())

			queued := queuedItems()
			Expect(queued).To(queueItemFor("ar", artistID("Pink Floyd")))
			Expect(queued).ToNot(ContainElement(HaveField("ItemID", artistID("The Beatles"))))
		})

		It("re-enqueues the artist when their artist image is replaced in place", func() {
			fsys.Add("The Beatles/artist.jpg", image("beatles-artist-v2"))

			Expect(runScanner(ctx, false)).To(Succeed())

			Expect(queuedItems()).To(queueItemFor("ar", artistID("The Beatles")))
		})

		It("enqueues every artist under the folder when a shared artist image is added", func() {
			fsys.Add("artist.png", image("shared-artist-v1"))

			Expect(runScanner(ctx, false)).To(Succeed())

			queued := queuedItems()
			Expect(queued).To(queueItemFor("ar", artistID("The Beatles")))
			Expect(queued).To(queueItemFor("ar", artistID("Pink Floyd")))
		})

		It("enqueues the artist when an image lands in a folder first seen by a quick scan", func() {
			// A quick scan must persist an artist folder that holds only subfolders, or the
			// artist.jpg added later has no previous state to diff against.
			kraftwerk := template(_t{"albumartist": "Kraftwerk", "album": "Autobahn", "year": 1974})
			files := fsys.MapFS
			files["Kraftwerk/Autobahn/01 - Autobahn.mp3"] = kraftwerk(track(1, "Autobahn"))
			fsys.SetFiles(files)
			// Backdate the previous scan so this one's new artists are unambiguously newer:
			// RefreshStats picks touched artists with a strict artist.updated_at >
			// library.last_scan_at, and Windows' coarse clock can put both in one tick.
			_, err := sqlb.Expr("UPDATE library SET last_scan_at = ?", time.Now().Add(-time.Hour)).Exec(ctx, db.Db())
			Expect(err).ToNot(HaveOccurred())
			Expect(runScanner(ctx, false)).To(Succeed())
			resolveQueuedArtwork()

			fsys.Add("Kraftwerk/artist.jpg", image("kraftwerk-artist-v1"))
			Expect(runScanner(ctx, false)).To(Succeed())

			Expect(queuedItems()).To(queueItemFor("ar", artistID("Kraftwerk")))
		})

		It("does not enqueue anything on a repeat full scan with no image changes", func() {
			Expect(runScanner(ctx, true)).To(Succeed())

			Expect(queuedItems()).To(BeEmpty())
		})
	})

	Context("Artist with atomic non-ASCII letters, 'GØGGS'", func() {
		BeforeEach(func() {
			goggs := template(_t{"albumartist": "GØGGS", "album": "Pre Strike Sweep", "year": 2018})
			createFS(fstest.MapFS{
				"GØGGS/Pre Strike Sweep/01 - Falling For You.mp3": goggs(track(1, "Falling For You")),
			})
		})

		searchNormalized := func() string {
			var sn string
			Expect(db.Db().QueryRowContext(ctx,
				"SELECT search_normalized FROM artist WHERE name = 'GØGGS'").Scan(&sn)).To(Succeed())
			return sn
		}

		It("repopulates a stale search_normalized on a full rescan", func() {
			Expect(runScanner(ctx, true)).To(Succeed())
			Expect(searchNormalized()).To(Equal("GOGGS"))

			// Simulate the stale value left by the FTS5 migration's SQL back-fill
			_, err := db.Db().ExecContext(ctx, "UPDATE artist SET search_normalized = '' WHERE name = 'GØGGS'")
			Expect(err).ToNot(HaveOccurred())

			// Backdate the folder so the next full scan reliably sees it as outdated.
			// isOutdated() compares folder.updated_at (written by this scan) against the
			// next scan's last_scan_started_at with a strict Before(); back-to-back scans
			// can capture both within one clock tick on Windows (coarse wall-clock), making
			// the refresh flaky. Backdating forces the comparison to be unambiguous.
			_, err = sqlb.Expr("UPDATE folder SET updated_at = ?", time.Now().Add(-time.Hour)).Exec(ctx, db.Db())
			Expect(err).ToNot(HaveOccurred())

			Expect(runScanner(ctx, true)).To(Succeed())
			Expect(searchNormalized()).To(Equal("GOGGS"))
		})
	})

	Context("Ignored entries", func() {
		BeforeEach(func() {
			revolver := template(_t{"albumartist": "The Beatles", "album": "Revolver", "year": 1966})
			createFS(fstest.MapFS{
				"The Beatles/Revolver/01 - Taxman.mp3":   revolver(track(1, "Taxman")),
				"The Beatles/Revolver/._01 - Taxman.mp3": &fstest.MapFile{Data: []byte("garbage data")},
			})
		})

		It("should not import the ignored file", func() {
			Expect(runScanner(ctx, true)).To(Succeed())

			mfs, err := ds.MediaFile().GetAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(mfs).To(HaveLen(1))
			for _, mf := range mfs {
				Expect(mf.Title).To(Equal("Taxman"))
				Expect(mf.Path).To(Equal("The Beatles/Revolver/01 - Taxman.mp3"))
			}
		})
	})

	Context("Same album in two different folders", func() {
		BeforeEach(func() {
			revolver := template(_t{"albumartist": "The Beatles", "album": "Revolver", "year": 1966})
			createFS(fstest.MapFS{
				"The Beatles/Revolver/01 - Taxman.mp3":         revolver(track(1, "Taxman")),
				"The Beatles/Revolver2/02 - Eleanor Rigby.mp3": revolver(track(2, "Eleanor Rigby")),
			})
		})

		It("should import as one album", func() {
			Expect(runScanner(ctx, true)).To(Succeed())

			albums, err := ds.Album().GetAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(albums).To(HaveLen(1))

			mfs, err := ds.MediaFile().GetAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(mfs).To(HaveLen(2))
			for _, mf := range mfs {
				Expect(mf.AlbumID).To(Equal(albums[0].ID))
			}
		})
	})

	Context("Same album, different release dates", func() {
		BeforeEach(func() {
			help := template(_t{"albumartist": "The Beatles", "album": "Help!", "releasedate": 1965})
			help2 := template(_t{"albumartist": "The Beatles", "album": "Help!", "releasedate": 2000})
			createFS(fstest.MapFS{
				"The Beatles/Help!/01 - Help!.mp3":            help(track(1, "Help!")),
				"The Beatles/Help! (remaster)/01 - Help!.mp3": help2(track(1, "Help!")),
			})
		})

		It("should import as one album with the default album PID", func() {
			Expect(runScanner(ctx, true)).To(Succeed())

			albums, err := ds.Album().GetAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(albums).To(HaveLen(1))
		})

		It("should import as two distinct albums when the album PID has releasedate", func() {
			conf.Update(func(c *conf.Options) {
				c.PID.Album = "musicbrainz_albumid|albumartistid,album,albumversion,releasedate"
			})
			Expect(runScanner(ctx, true)).To(Succeed())

			albums, err := ds.Album().GetAll(ctx, model.QueryOptions{Sort: "release_date"})
			Expect(err).ToNot(HaveOccurred())
			Expect(albums).To(HaveLen(2))
			Expect(albums[0]).To(SatisfyAll(
				HaveField("Name", Equal("Help!")),
				HaveField("ReleaseDate", Equal("1965")),
			))
			Expect(albums[1]).To(SatisfyAll(
				HaveField("Name", Equal("Help!")),
				HaveField("ReleaseDate", Equal("2000")),
			))
		})
	})

	Context("Recently added timestamps", func() {
		var fsys storagetest.FakeFS
		oldBirth := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		newerBirth := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
		modTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		withTimes := func(birth time.Time, tags _t) func(...map[string]any) *fstest.MapFile {
			return template(tags, storagetest.BirthTime(birth.Format(time.RFC3339)), storagetest.ModTime(modTime.Format(time.RFC3339)))
		}

		BeforeEach(func() {
			first := withTimes(newerBirth, _t{"albumartist": "Artist", "album": "First Scanned"})
			fsys = createFS(fstest.MapFS{
				"Artist/First Scanned/01.mp3": first(track(1, "One")),
			})
		})

		getAlbum := func(name string) model.Album {
			GinkgoHelper()
			albums, err := ds.Album().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"album.name": name}})
			Expect(err).ToNot(HaveOccurred())
			Expect(albums).To(HaveLen(1))
			return albums[0]
		}

		It("dates a new album by its first scan, keeping the file birth time apart", func() {
			scanStart := time.Now().Truncate(time.Millisecond) // as stored
			Expect(runScanner(ctx, true)).To(Succeed())

			album := getAlbum("First Scanned")
			Expect(album.CreatedAt).To(BeTemporally(">=", scanStart))
			Expect(album.BirthTime).To(BeTemporally("==", newerBirth))
			Expect(album.UpdatedAt).To(BeTemporally("==", modTime))
		})

		It("keeps the album timestamps stable across full scans", func() {
			Expect(runScanner(ctx, true)).To(Succeed())
			before := getAlbum("First Scanned")

			Expect(runScanner(ctx, true)).To(Succeed())
			after := getAlbum("First Scanned")
			Expect(after.CreatedAt).To(BeTemporally("==", before.CreatedAt))
			Expect(after.BirthTime).To(BeTemporally("==", before.BirthTime))

			mfs, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"album_id": after.ID}})
			Expect(err).ToNot(HaveOccurred())
			Expect(after.Equals(mfs.ToAlbum())).To(BeTrue(), "phase 3 would rewrite an unchanged album on every scan")
		})

		DescribeTable("orders a later-scanned album with older files by the configured mode",
			func(mode string, expected []string) {
				Expect(runScanner(ctx, true)).To(Succeed())
				older := withTimes(oldBirth, _t{"albumartist": "Artist", "album": "Old Files"})
				// Same folder, so the fake FS needs no new directory entry; the tags make it another album
				fsys.Add("Artist/First Scanned/old.mp3", older(track(1, "One")), time.Now().Add(time.Second))
				Expect(runScanner(ctx, false)).To(Succeed())

				conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = mode })
				// A repository reads the sort mode once, on its first use, so this needs a new store
				albums, err := persistence.New(db.Db()).Album().GetAll(ctx, model.QueryOptions{Sort: "recently_added", Order: "desc"})
				Expect(err).ToNot(HaveOccurred())
				Expect(slice.Map(albums, func(a model.Album) string { return a.Name })).To(Equal(expected))
			},
			Entry("scan", consts.RecentlyAddedByScan, []string{"Old Files", "First Scanned"}),
			Entry("birth", consts.RecentlyAddedByBirth, []string{"First Scanned", "Old Files"}),
		)
	})

	Describe("Library changes'", func() {
		var help, revolver func(...map[string]any) *fstest.MapFile
		var fsys storagetest.FakeFS
		var findByPath func(string) (*model.MediaFile, error)
		var beatlesMBID = uuid.NewString()

		BeforeEach(func() {
			By("Having two MP3 albums")
			beatles := _t{
				"artist":               "The Beatles",
				"artistsort":           "Beatles, The",
				"musicbrainz_artistid": beatlesMBID,
			}
			help = template(beatles, _t{"album": "Help!", "year": 1965})
			revolver = template(beatles, _t{"album": "Revolver", "year": 1966})
			fsys = createFS(fstest.MapFS{
				"The Beatles/Help!/01 - Help!.mp3":            help(track(1, "Help!")),
				"The Beatles/Help!/02 - The Night Before.mp3": help(track(2, "The Night Before")),
				"The Beatles/Revolver/01 - Taxman.mp3":        revolver(track(1, "Taxman")),
				"The Beatles/Revolver/02 - Eleanor Rigby.mp3": revolver(track(2, "Eleanor Rigby")),
			})

			By("Doing a full scan")
			Expect(runScanner(ctx, true)).To(Succeed())
			Expect(ds.MediaFile().CountAll(ctx)).To(Equal(int64(4)))
			findByPath = createFindByPath(ctx, ds)
		})

		It("adds new files to the library", func() {
			fsys.Add("The Beatles/Revolver/03 - I'm Only Sleeping.mp3", revolver(track(3, "I'm Only Sleeping")))

			Expect(runScanner(ctx, false)).To(Succeed())
			Expect(ds.MediaFile().CountAll(ctx)).To(Equal(int64(5)))
			mf, err := findByPath("The Beatles/Revolver/03 - I'm Only Sleeping.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.Title).To(Equal("I'm Only Sleeping"))
		})

		It("updates tags of a file in the library", func() {
			fsys.UpdateTags("The Beatles/Revolver/02 - Eleanor Rigby.mp3", _t{"title": "Eleanor Rigby (remix)"})

			Expect(runScanner(ctx, false)).To(Succeed())
			Expect(ds.MediaFile().CountAll(ctx)).To(Equal(int64(4)))
			mf, _ := findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(mf.Title).To(Equal("Eleanor Rigby (remix)"))
		})

		It("upgrades file with same format in the library", func() {
			fsys.Add("The Beatles/Revolver/01 - Taxman.mp3", revolver(track(1, "Taxman", _t{"bitrate": 640})))

			Expect(runScanner(ctx, false)).To(Succeed())
			Expect(ds.MediaFile().CountAll(ctx)).To(Equal(int64(4)))
			mf, _ := findByPath("The Beatles/Revolver/01 - Taxman.mp3")
			Expect(mf.BitRate).To(Equal(640))
		})

		Context("lyrics files", func() {
			lyricsOf := func(folder string) map[string]model.LyricsTiming {
				GinkgoHelper()
				f, err := ds.Folder().GetByPath(ctx, lib, folder)
				Expect(err).ToNot(HaveOccurred())
				return f.LyricsFiles
			}
			lrc := func(modTime time.Time) *fstest.MapFile {
				return &fstest.MapFile{Data: []byte("[00:01.00]Let me tell you how it will be"), ModTime: modTime}
			}

			It("records lyrics files matching LyricsPriority suffixes, with their timing", func() {
				Expect(lyricsOf("The Beatles/Revolver")).To(Equal(map[string]model.LyricsTiming{}))

				fsys.Add("The Beatles/Revolver/01 - Taxman.lrc", lrc(time.Now()))
				fsys.Add("The Beatles/Revolver/02 - Eleanor Rigby.TXT", &fstest.MapFile{Data: []byte("Ah, look at all the lonely people")})
				fsys.Add("The Beatles/Revolver/notes.nfo", &fstest.MapFile{Data: []byte("x")})

				Expect(runScanner(ctx, false)).To(Succeed())
				Expect(lyricsOf("The Beatles/Revolver")).To(Equal(map[string]model.LyricsTiming{
					"01 - Taxman.lrc": model.LyricsTimingLine, "02 - Eleanor Rigby.TXT": model.LyricsTimingPlain,
				}))
				Expect(lyricsOf("The Beatles/Help!")).To(Equal(map[string]model.LyricsTiming{}))
			})

			It("forgets a removed lyrics file even when the folder mtime is unchanged", func() {
				fsys.Add("The Beatles/Revolver/01 - Taxman.lrc", lrc(time.Now().Add(-time.Hour)))
				Expect(runScanner(ctx, false)).To(Succeed())
				Expect(lyricsOf("The Beatles/Revolver")).To(HaveKey("01 - Taxman.lrc"))

				fsys.Remove("The Beatles/Revolver/01 - Taxman.lrc", time.Unix(0, 0))
				Expect(runScanner(ctx, false)).To(Succeed())
				Expect(lyricsOf("The Beatles/Revolver")).To(Equal(map[string]model.LyricsTiming{}))
			})

			It("updates the timing when only the lyrics file is edited", func() {
				const taxmanLrc = "The Beatles/Revolver/01 - Taxman.lrc"
				fsys.Add(taxmanLrc, &fstest.MapFile{Data: []byte("Let me tell you"), ModTime: time.Now().Add(-time.Hour)})
				Expect(runScanner(ctx, false)).To(Succeed())
				Expect(lyricsOf("The Beatles/Revolver")).To(HaveKeyWithValue("01 - Taxman.lrc", model.LyricsTimingPlain))

				fsys.Add(taxmanLrc, lrc(time.Now()))
				Expect(runScanner(ctx, false)).To(Succeed())
				Expect(lyricsOf("The Beatles/Revolver")).To(HaveKeyWithValue("01 - Taxman.lrc", model.LyricsTimingLine))
			})

			It("records the lyrics files of a folder with an unreadable track", func() {
				fsys.Add("The Beatles/Revolver/05 - Broken.mp3", revolver(track(5, "Broken")))
				fsys.SetError("The Beatles/Revolver/05 - Broken.mp3", errors.New("read error"))
				fsys.Add("The Beatles/Revolver/01 - Taxman.lrc", lrc(time.Now()))

				Expect(runScanner(ctx, false)).To(Succeed())
				Expect(lyricsOf("The Beatles/Revolver")).To(HaveKeyWithValue("01 - Taxman.lrc", model.LyricsTimingLine))
			})

			It("picks up lyrics files with new suffixes when LyricsPriority changes", func() {
				fsys.Add("The Beatles/Revolver/01 - Taxman.lyr", lrc(time.Now().Add(-time.Hour)))
				Expect(runScanner(ctx, false)).To(Succeed())
				Expect(lyricsOf("The Beatles/Revolver")).To(Equal(map[string]model.LyricsTiming{}))

				conf.Update(func(c *conf.Options) { c.LyricsPriority = ".lyr,embedded" })
				Expect(runScanner(ctx, false)).To(Succeed())
				Expect(lyricsOf("The Beatles/Revolver")).To(HaveKey("01 - Taxman.lyr"))
			})

			It("keeps folders up to date when LyricsPriority only changes order or case", func() {
				hashOf := func() string {
					GinkgoHelper()
					f, err := ds.Folder().GetByPath(ctx, lib, "The Beatles/Revolver")
					Expect(err).ToNot(HaveOccurred())
					return f.Hash
				}
				conf.Update(func(c *conf.Options) { c.LyricsPriority = ".lrc,.txt,embedded" })
				Expect(runScanner(ctx, false)).To(Succeed())
				before := hashOf()

				conf.Update(func(c *conf.Options) { c.LyricsPriority = "embedded,.TXT,.lrc" })
				Expect(runScanner(ctx, false)).To(Succeed())
				Expect(hashOf()).To(Equal(before))
			})

			It("does not re-read tags of unchanged files", func() {
				before, err := findByPath("The Beatles/Revolver/01 - Taxman.mp3")
				Expect(err).ToNot(HaveOccurred())

				fsys.Add("The Beatles/Revolver/01 - Taxman.lrc", lrc(time.Now()))
				Expect(runScanner(ctx, false)).To(Succeed())

				after, err := findByPath("The Beatles/Revolver/01 - Taxman.mp3")
				Expect(err).ToNot(HaveOccurred())
				Expect(after.UpdatedAt).To(Equal(before.UpdatedAt))
			})

			It("does not re-read tags of a file whose mtime has sub-millisecond precision", func() {
				const taxman = "The Beatles/Revolver/01 - Taxman.mp3"
				mtime := time.Now().Add(time.Hour).Truncate(time.Second).Add(123_456_789)
				fsys.UpdateTags(taxman, _t{}, mtime)
				Expect(runScanner(ctx, false)).To(Succeed())

				fsys.UpdateTags(taxman, _t{"title": "Not re-read"}, mtime)
				fsys.Add("The Beatles/Revolver/01 - Taxman.lrc", lrc(time.Now()))
				Expect(runScanner(ctx, false)).To(Succeed())

				mf, err := findByPath(taxman)
				Expect(err).ToNot(HaveOccurred())
				Expect(mf.Title).To(Equal("Taxman"))
			})
		})

		It("detects a file was moved to a different folder", func() {
			tests.SkipOnWindows("coarse clock can give a new track the scan start time, so the move is missed (#6342)")
			By("Storing the original ID")
			original, err := findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			originalId := original.ID

			By("Moving the file to a different folder")
			fsys.Move("The Beatles/Revolver/02 - Eleanor Rigby.mp3", "The Beatles/Help!/02 - Eleanor Rigby.mp3")

			By("Rescanning the library")
			Expect(runScanner(ctx, false)).To(Succeed())

			By("Checking the old file is not in the library")
			Expect(ds.MediaFile().CountAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"missing": false},
			})).To(Equal(int64(4)))
			_, err = findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(err).To(MatchError(model.ErrNotFound))

			By("Checking the new file is in the library")
			Expect(ds.MediaFile().CountAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"missing": true},
			})).To(BeZero())
			mf, err := findByPath("The Beatles/Help!/02 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.Title).To(Equal("Eleanor Rigby"))
			Expect(mf.Missing).To(BeFalse())

			By("Checking the new file has the same ID as the original")
			Expect(mf.ID).To(Equal(originalId))
		})

		It("forgets a moved track's artwork state, which still points at the old path", func() {
			tests.SkipOnWindows("coarse clock can give a new track the scan start time, so the move is missed (#6342)")
			original, err := findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(ds.Artwork().PutItemArtwork(ctx, &model.ItemArtwork{
				ItemKind: "mf", ItemID: original.ID, ImageType: model.ImageTypePrimary,
				Source: "embedded", Hash: "oldhash", SourcePath: "/music/The Beatles/Revolver/02 - Eleanor Rigby.mp3",
			})).To(Succeed())

			fsys.Move("The Beatles/Revolver/02 - Eleanor Rigby.mp3", "The Beatles/Revolver/03 - Eleanor Rigby.mp3")
			Expect(runScanner(ctx, false)).To(Succeed())

			moved, err := findByPath("The Beatles/Revolver/03 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(moved.ID).To(Equal(original.ID))
			_, err = ds.Artwork().GetItemArtwork(ctx, model.KindMediaFileArtwork, original.ID, model.ImageTypePrimary)
			Expect(err).To(MatchError(model.ErrNotFound))
		})

		It("restarts a moved track's queued artwork, so a worker mid-resolve cannot settle it for the old path", func() {
			tests.SkipOnWindows("coarse clock can give a new track the scan start time, so the move is missed (#6342)")
			original, err := findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			seenRetryAt := queueTrackBackdated(original.ID)

			fsys.Move("The Beatles/Revolver/02 - Eleanor Rigby.mp3", "The Beatles/Revolver/03 - Eleanor Rigby.mp3")
			Expect(runScanner(ctx, false)).To(Succeed())

			expectQueuedTrackSurvivesStaleSettle(original.ID, seenRetryAt)
		})

		It("detects a move after a scan is interrupted by an error", func() {
			tests.SkipOnWindows("coarse clock can give a new track the scan start time, so the move is missed (#6342)")
			By("Storing the original ID")
			By("Moving the file to a different folder")
			fsys.Move("The Beatles/Revolver/01 - Taxman.mp3", "The Beatles/Help!/01 - Taxman.mp3")

			By("Interrupting the scan with an error before the move is processed")
			spy.getMissingAndMatchingErr = errors.New("I/O read error")
			Expect(runScanner(ctx, false)).To(MatchError(ContainSubstring("I/O read error")))

			By("Checking the both instances of the file are in the lib")
			Expect(ds.MediaFile().CountAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"title": "Taxman"},
			})).To(Equal(int64(2)))

			By("Rescanning the library without error")
			spy.getMissingAndMatchingErr = nil
			Expect(runScanner(ctx, false)).To(Succeed())

			By("Checking the old file is not in the library")
			mfs, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"title": "Taxman"},
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(mfs).To(HaveLen(1))
			Expect(mfs[0].Path).To(Equal("The Beatles/Help!/01 - Taxman.mp3"))
		})

		It("detects file format upgrades", func() {
			tests.SkipOnWindows("coarse clock can give a new track the scan start time, so the move is missed (#6342)")
			By("Storing the original ID")
			original, err := findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			originalId := original.ID

			By("Replacing the file with a different format")
			fsys.Move("The Beatles/Revolver/02 - Eleanor Rigby.mp3", "The Beatles/Revolver/02 - Eleanor Rigby.flac")

			By("Rescanning the library")
			Expect(runScanner(ctx, false)).To(Succeed())

			By("Checking the old file is not in the library")
			Expect(ds.MediaFile().CountAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"missing": true},
			})).To(BeZero())
			_, err = findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(err).To(MatchError(model.ErrNotFound))

			By("Checking the new file is in the library")
			Expect(ds.MediaFile().CountAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"missing": false},
			})).To(Equal(int64(4)))
			mf, err := findByPath("The Beatles/Revolver/02 - Eleanor Rigby.flac")
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.Title).To(Equal("Eleanor Rigby"))
			Expect(mf.Missing).To(BeFalse())

			By("Checking the new file has the same ID as the original")
			Expect(mf.ID).To(Equal(originalId))
		})

		It("keeps the time a track went missing when its folder is rescanned", func() {
			By("Removing a file")
			fsys.Remove("The Beatles/Revolver/02 - Eleanor Rigby.mp3")

			By("Rescanning the library")
			Expect(runScanner(ctx, false)).To(Succeed())
			missing, err := findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(missing.Missing).To(BeTrue())

			By("Changing the same folder and rescanning")
			fsys.Add("The Beatles/Revolver/03 - I'm Only Sleeping.mp3", revolver(track(3, "I'm Only Sleeping")))
			Expect(runScanner(ctx, false)).To(Succeed())

			By("Running a full scan")
			Expect(runScanner(ctx, true)).To(Succeed())

			By("Checking the track is still missing, with its original time")
			mf, err := findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.Missing).To(BeTrue())
			Expect(mf.UpdatedAt).To(Equal(missing.UpdatedAt))
		})

		It("refreshes an album with an already missing track when its other tracks move to another album", func() {
			By("Removing a file")
			fsys.Remove("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(runScanner(ctx, false)).To(Succeed())
			// Both backdated, so only the next scan's album touch can make the old album newer than last_scan_at,
			// and the two cannot tie on Windows' coarse clock.
			_, err := sqlb.Expr("UPDATE album SET imported_at = ?", time.Now().Add(-2*time.Hour)).Exec(ctx, db.Db())
			Expect(err).ToNot(HaveOccurred())
			_, err = sqlb.Expr("UPDATE library SET last_scan_at = ?", time.Now().Add(-time.Hour)).Exec(ctx, db.Db())
			Expect(err).ToNot(HaveOccurred())
			missing, err := findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(missing.Missing).To(BeTrue())
			oldAlbumID := missing.AlbumID

			By("Retagging the remaining track to a different album")
			fsys.UpdateTags("The Beatles/Revolver/01 - Taxman.mp3", _t{"album": "Revolver (Remastered)"})
			Expect(runScanner(ctx, false)).To(Succeed())
			taxman, err := findByPath("The Beatles/Revolver/01 - Taxman.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(taxman.AlbumID).ToNot(Equal(oldAlbumID))

			By("Checking the old album was refreshed and is now missing")
			albums, err := ds.Album().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"album.id": oldAlbumID}})
			Expect(err).ToNot(HaveOccurred())
			Expect(albums).To(HaveLen(1))
			Expect(albums[0].Missing).To(BeTrue())
		})

		It("detects old missing tracks being added back", func() {
			By("Removing a file")
			origFile := fsys.Remove("The Beatles/Revolver/02 - Eleanor Rigby.mp3")

			By("Rescanning the library")
			Expect(runScanner(ctx, false)).To(Succeed())

			By("Checking the file is marked as missing")
			Expect(ds.MediaFile().CountAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"missing": false},
			})).To(Equal(int64(3)))
			mf, err := findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.Missing).To(BeTrue())

			By("Adding the file back")
			fsys.Add("The Beatles/Revolver/02 - Eleanor Rigby.mp3", origFile)

			By("Rescanning the library again")
			Expect(runScanner(ctx, false)).To(Succeed())

			By("Checking the file is not marked as missing")
			Expect(ds.MediaFile().CountAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"missing": false},
			})).To(Equal(int64(4)))
			mf, err = findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.Missing).To(BeFalse())

			By("Removing it again")
			fsys.Remove("The Beatles/Revolver/02 - Eleanor Rigby.mp3")

			By("Rescanning the library again")
			Expect(runScanner(ctx, false)).To(Succeed())

			By("Checking the file is marked as missing")
			mf, err = findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.Missing).To(BeTrue())

			By("Adding the file back in a different folder")
			fsys.Add("The Beatles/Help!/02 - Eleanor Rigby.mp3", origFile)

			By("Rescanning the library once more")
			Expect(runScanner(ctx, false)).To(Succeed())

			By("Checking the file was found in the new folder")
			Expect(ds.MediaFile().CountAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"missing": false},
			})).To(Equal(int64(4)))
			mf, err = findByPath("The Beatles/Help!/02 - Eleanor Rigby.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.Missing).To(BeFalse())
		})

		It("leaves no non-missing orphan artist after purging an artist's only content", func() {
			// Guards the orphan case: with PurgeMissing on, removing an artist's last file hard-deletes
			// its media_file_artists rows, RefreshStats recomputes its stats to '{}', and the cleanup
			// drops its last library_artist row — leaving the artist row alive but orphaned. RefreshStats
			// must then mark it missing (see markOrphansMissing).
			DeferCleanup(conf.SnapshotConfig())
			conf.Update(func(c *conf.Options) { c.Scanner.PurgeMissing = consts.PurgeMissingAlways })
			// GC would delete the orphan outright, hiding whether RefreshStats marked it missing
			spy.skipGC = true

			By("Starting from a library where Pink Floyd has its own single album")
			floyd := template(_t{"artist": "Pink Floyd", "album": "The Wall", "year": 1979})
			fsys = createFS(fstest.MapFS{
				"The Beatles/Help!/01 - Help!.mp3":            help(track(1, "Help!")),
				"The Beatles/Help!/02 - The Night Before.mp3": help(track(2, "The Night Before")),
				"The Beatles/Revolver/01 - Taxman.mp3":        revolver(track(1, "Taxman")),
				"The Beatles/Revolver/02 - Eleanor Rigby.mp3": revolver(track(2, "Eleanor Rigby")),
				"Pink Floyd/The Wall/01 - Another Brick.mp3":  floyd(track(1, "Another Brick in the Wall")),
			})
			Expect(runScanner(ctx, true)).To(Succeed())

			nonMissingArtists := func() []string {
				aa, err := ds.Artist().GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"missing": false}})
				Expect(err).ToNot(HaveOccurred())
				return slice.Map(aa, func(a model.Artist) string { return a.Name })
			}
			orphanCount := func() int64 {
				var n int64
				Expect(db.Db().QueryRowContext(ctx,
					"SELECT count(*) FROM artist WHERE missing = false "+
						"AND id NOT IN (SELECT artist_id FROM library_artist)").Scan(&n)).To(Succeed())
				return n
			}
			// Read the artist row directly: selectArtist inner-joins library_artist, so an orphan never
			// surfaces through the repository. Returns a descriptive string for clear test failures.
			floydState := func() string {
				var m bool
				err := db.Db().QueryRowContext(ctx,
					"SELECT missing FROM artist WHERE name = 'Pink Floyd'").Scan(&m)
				if errors.Is(err, sql.ErrNoRows) {
					return "NOT_FOUND"
				}
				Expect(err).ToNot(HaveOccurred())
				if m {
					return "MISSING"
				}
				return "PRESENT"
			}

			By("Confirming Pink Floyd is visible after the import, with no orphan")
			Expect(nonMissingArtists()).To(ContainElement("Pink Floyd"))
			Expect(floydState()).To(Equal("PRESENT"))
			Expect(orphanCount()).To(BeZero())

			By("Removing all of Pink Floyd's files and rescanning")
			fsys.Remove("Pink Floyd/The Wall/01 - Another Brick.mp3")
			Expect(runScanner(ctx, true)).To(Succeed())

			By("Checking Pink Floyd's row survives but is marked missing, leaving no orphan")
			Expect(floydState()).To(Equal("MISSING"))
			Expect(orphanCount()).To(BeZero())
			// The Beatles keep their content, so the fix must not over-mark them.
			Expect(nonMissingArtists()).To(ContainElement("The Beatles"))
		})

		It("does not override artist fields when importing an undertagged file", func() {
			By("Making sure artist in the DB contains MBID and sort name")
			aa, err := ds.Artist().GetAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"name": "The Beatles"},
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(aa).To(HaveLen(1))
			Expect(aa[0].Name).To(Equal("The Beatles"))
			Expect(aa[0].MbzArtistID).To(Equal(beatlesMBID))
			Expect(aa[0].SortArtistName).To(Equal("Beatles, The"))

			By("Adding a new undertagged file (no MBID or sort name)")
			newTrack := revolver(track(4, "Love You Too",
				_t{"artist": "The Beatles", "musicbrainz_artistid": "", "artistsort": ""}),
			)
			fsys.Add("The Beatles/Revolver/04 - Love You Too.mp3", newTrack)

			By("Doing a partial scan")
			Expect(runScanner(ctx, false)).To(Succeed())

			By("Asserting MediaFile have the artist name, but not the MBID or sort name")
			mf, err := findByPath("The Beatles/Revolver/04 - Love You Too.mp3")
			Expect(err).ToNot(HaveOccurred())
			Expect(mf.Title).To(Equal("Love You Too"))
			Expect(mf.AlbumArtist).To(Equal("The Beatles"))
			Expect(mf.MbzAlbumArtistID).To(BeEmpty())
			Expect(mf.SortArtistName).To(BeEmpty())

			By("Makingsure the artist in the DB has not changed")
			aa, err = ds.Artist().GetAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"name": "The Beatles"},
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(aa).To(HaveLen(1))
			Expect(aa[0].Name).To(Equal("The Beatles"))
			Expect(aa[0].MbzArtistID).To(Equal(beatlesMBID))
			Expect(aa[0].SortArtistName).To(Equal("Beatles, The"))
		})

		Context("When PurgeMissing is configured", func() {
			When("PurgeMissing is set to 'never'", func() {
				BeforeEach(func() {
					DeferCleanup(conf.SnapshotConfig())
					conf.Update(func(c *conf.Options) { c.Scanner.PurgeMissing = consts.PurgeMissingNever })
				})

				It("should mark files as missing but not delete them", func() {
					By("Running initial scan")
					Expect(runScanner(ctx, true)).To(Succeed())

					By("Removing a file")
					fsys.Remove("The Beatles/Revolver/02 - Eleanor Rigby.mp3")

					By("Running another scan")
					Expect(runScanner(ctx, true)).To(Succeed())

					By("Checking files are marked as missing but not deleted")
					count, err := ds.MediaFile().CountAll(ctx, model.QueryOptions{
						Filters: sqlb.Eq{"missing": true},
					})
					Expect(err).ToNot(HaveOccurred())
					Expect(count).To(Equal(int64(1)))

					mf, err := findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
					Expect(err).ToNot(HaveOccurred())
					Expect(mf.Missing).To(BeTrue())
				})
			})

			When("PurgeMissing is set to 'always'", func() {
				BeforeEach(func() {
					conf.Update(func(c *conf.Options) { c.Scanner.PurgeMissing = consts.PurgeMissingAlways })
				})

				It("should purge missing files on any scan", func() {
					By("Running initial scan")
					Expect(runScanner(ctx, false)).To(Succeed())

					By("Removing a file")
					fsys.Remove("The Beatles/Revolver/02 - Eleanor Rigby.mp3")

					By("Running an incremental scan")
					Expect(runScanner(ctx, false)).To(Succeed())

					By("Checking missing files are deleted")
					count, err := ds.MediaFile().CountAll(ctx, model.QueryOptions{
						Filters: sqlb.Eq{"missing": true},
					})
					Expect(err).ToNot(HaveOccurred())
					Expect(count).To(BeZero())

					_, err = findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
					Expect(err).To(MatchError(model.ErrNotFound))
				})
			})

			When("PurgeMissing is set to 'full'", func() {
				BeforeEach(func() {
					conf.Update(func(c *conf.Options) { c.Scanner.PurgeMissing = consts.PurgeMissingFull })
				})

				It("should not purge missing files on incremental scans", func() {
					By("Running initial scan")
					Expect(runScanner(ctx, true)).To(Succeed())

					By("Removing a file")
					fsys.Remove("The Beatles/Revolver/02 - Eleanor Rigby.mp3")

					By("Running an incremental scan")
					Expect(runScanner(ctx, false)).To(Succeed())

					By("Checking files are marked as missing but not deleted")
					count, err := ds.MediaFile().CountAll(ctx, model.QueryOptions{
						Filters: sqlb.Eq{"missing": true},
					})
					Expect(err).ToNot(HaveOccurred())
					Expect(count).To(Equal(int64(1)))

					mf, err := findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
					Expect(err).ToNot(HaveOccurred())
					Expect(mf.Missing).To(BeTrue())
				})

				It("should purge missing files only on full scans", func() {
					By("Running initial scan")
					Expect(runScanner(ctx, true)).To(Succeed())

					By("Removing a file")
					fsys.Remove("The Beatles/Revolver/02 - Eleanor Rigby.mp3")

					By("Running a full scan")
					Expect(runScanner(ctx, true)).To(Succeed())

					By("Checking missing files are deleted")
					count, err := ds.MediaFile().CountAll(ctx, model.QueryOptions{
						Filters: sqlb.Eq{"missing": true},
					})
					Expect(err).ToNot(HaveOccurred())
					Expect(count).To(BeZero())

					_, err = findByPath("The Beatles/Revolver/02 - Eleanor Rigby.mp3")
					Expect(err).To(MatchError(model.ErrNotFound))
				})
			})
		})
	})

	Describe("Interrupted scan resumption", func() {
		var fsys storagetest.FakeFS
		var help func(...map[string]any) *fstest.MapFile

		BeforeEach(func() {
			help = template(_t{"albumartist": "The Beatles", "album": "Help!", "year": 1965})
			fsys = createFS(fstest.MapFS{
				"The Beatles/Help!/01 - Help!.mp3":            help(track(1, "Help!")),
				"The Beatles/Help!/02 - The Night Before.mp3": help(track(2, "The Night Before")),
			})
		})

		simulateInterruptedScan := func(fullScan bool) {
			// Call ScanBegin to properly set LastScanStartedAt and FullScanInProgress
			// This simulates what would happen if a scan was interrupted (ScanBegin called but ScanEnd not)
			Expect(ds.Library().ScanBegin(ctx, lib.ID, fullScan)).To(Succeed())

			// Verify the update was persisted
			reloaded, err := ds.Library().Get(ctx, lib.ID)
			Expect(err).ToNot(HaveOccurred())
			Expect(reloaded.LastScanStartedAt).ToNot(BeZero())
			Expect(reloaded.FullScanInProgress).To(Equal(fullScan))
		}

		Context("when a quick scan is interrupted and resumed with a full scan request", func() {
			BeforeEach(func() {
				// First, complete a full scan to populate the database
				Expect(runScanner(ctx, true)).To(Succeed())

				// Verify files were imported
				mfs, err := ds.MediaFile().GetAll(ctx)
				Expect(err).ToNot(HaveOccurred())
				Expect(mfs).To(HaveLen(2))

				// Now simulate an interrupted quick scan
				// (LastScanStartedAt is set, FullScanInProgress is false)
				simulateInterruptedScan(false)
			})

			It("should rescan all folders when resumed as full scan", func() {
				// Update a tag without changing the folder hash by preserving the original modtime.
				// In a quick scan, this wouldn't be detected because the folder hash hasn't changed.
				// But in a full scan, all files should be re-read regardless of hash.
				origModTime := fsys.MapFS["The Beatles/Help!/01 - Help!.mp3"].ModTime
				fsys.UpdateTags("The Beatles/Help!/01 - Help!.mp3", _t{"comment": "updated comment"}, origModTime)

				// Resume with a full scan - this should process all folders
				// even though folder hashes haven't changed
				Expect(runScanner(ctx, true)).To(Succeed())

				// Verify the comment was updated (which means the folder was processed and file re-imported)
				mfs, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{
					Filters: sqlb.Eq{"title": "Help!"},
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(mfs).To(HaveLen(1))
				Expect(mfs[0].Comment).To(Equal("updated comment"))
			})
		})

		Context("when a full scan is interrupted and resumed with a quick scan request", func() {
			BeforeEach(func() {
				// First, complete a full scan to populate the database
				Expect(runScanner(ctx, true)).To(Succeed())

				// Verify files were imported
				mfs, err := ds.MediaFile().GetAll(ctx)
				Expect(err).ToNot(HaveOccurred())
				Expect(mfs).To(HaveLen(2))

				// Now simulate an interrupted full scan
				// (LastScanStartedAt is set, FullScanInProgress is true)
				simulateInterruptedScan(true)
			})

			It("should continue as full scan even when quick scan is requested", func() {
				// Update a tag without changing the folder hash by preserving the original modtime.
				origModTime := fsys.MapFS["The Beatles/Help!/01 - Help!.mp3"].ModTime
				fsys.UpdateTags("The Beatles/Help!/01 - Help!.mp3", _t{"comment": "full scan comment"}, origModTime)

				// Request a quick scan - but because a full scan was in progress,
				// it should continue as a full scan
				Expect(runScanner(ctx, false)).To(Succeed())

				// Verify the comment was updated (folder was processed despite unchanged hash)
				mfs, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{
					Filters: sqlb.Eq{"title": "Help!"},
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(mfs).To(HaveLen(1))
				Expect(mfs[0].Comment).To(Equal("full scan comment"))
			})
		})

		Context("when no scan was in progress", func() {
			BeforeEach(func() {
				// First, complete a full scan to populate the database
				Expect(runScanner(ctx, true)).To(Succeed())

				// Verify files were imported
				mfs, err := ds.MediaFile().GetAll(ctx)
				Expect(err).ToNot(HaveOccurred())
				Expect(mfs).To(HaveLen(2))

				// Library should have LastScanStartedAt cleared after successful scan
				updatedLib, err := ds.Library().Get(ctx, lib.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(updatedLib.LastScanStartedAt).To(BeZero())
				Expect(updatedLib.FullScanInProgress).To(BeFalse())
			})

			It("should respect the full scan flag for new scans", func() {
				// Update a tag without changing the folder hash by preserving the original modtime.
				origModTime := fsys.MapFS["The Beatles/Help!/01 - Help!.mp3"].ModTime
				fsys.UpdateTags("The Beatles/Help!/01 - Help!.mp3", _t{"comment": "new full scan"}, origModTime)

				// Start a new full scan
				Expect(runScanner(ctx, true)).To(Succeed())

				// Verify the comment was updated
				mfs, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{
					Filters: sqlb.Eq{"title": "Help!"},
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(mfs).To(HaveLen(1))
				Expect(mfs[0].Comment).To(Equal("new full scan"))
			})

			It("should not rescan unchanged folders during quick scan", func() {
				// Update a tag without changing the folder hash by preserving the original modtime.
				// This simulates editing tags in a file (e.g., with a tag editor) without modifying its timestamp.
				// In a quick scan, this should NOT be detected because the folder hash remains unchanged.
				origModTime := fsys.MapFS["The Beatles/Help!/01 - Help!.mp3"].ModTime
				fsys.UpdateTags("The Beatles/Help!/01 - Help!.mp3", _t{"comment": "should not appear"}, origModTime)

				// Do a quick scan - unchanged folders should be skipped
				Expect(runScanner(ctx, false)).To(Succeed())

				// Verify the comment was NOT updated (folder was skipped)
				mfs, err := ds.MediaFile().GetAll(ctx, model.QueryOptions{
					Filters: sqlb.Eq{"title": "Help!"},
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(mfs).To(HaveLen(1))
				Expect(mfs[0].Comment).To(BeEmpty())
			})
		})
	})

	Describe("RefreshStats", func() {
		var fsys storagetest.FakeFS
		var help func(...map[string]any) *fstest.MapFile

		BeforeEach(func() {
			// Create a simple filesystem for testing
			help = template(_t{"albumartist": "The Beatles", "album": "Help!", "year": 1965})
			fsys = createFS(fstest.MapFS{
				"The Beatles/Help!/01 - Help!.mp3": help(track(1, "Help!")),
			})
		})

		It("should call RefreshStats with allArtists only for full scans", func() {
			Expect(runScanner(ctx, true)).To(Succeed())

			fsys.Add("The Beatles/Help!/02 - The Night Before.mp3", help(track(2, "The Night Before")))
			Expect(runScanner(ctx, false)).To(Succeed())

			Expect(spy.refreshStatsCalls).To(Equal([]bool{true, false}))
		})

		It("should update artist stats during quick scans when new albums are added", func() {
			tests.SkipOnWindows("coarse clock can give the artist the last scan time, so the quick scan skips its stats (#6342)")

			By("Initial scan with one album")
			Expect(runScanner(ctx, true)).To(Succeed())

			// Verify initial artist stats - should have 1 album, 1 song
			artists, err := ds.Artist().GetAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"name": "The Beatles"},
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(artists).To(HaveLen(1))
			artist := artists[0]
			Expect(artist.AlbumCount).To(Equal(1)) // 1 album
			Expect(artist.SongCount).To(Equal(1))  // 1 song

			By("Adding files to an existing directory during incremental scan")
			// Add more files to the existing Help! album - this should trigger artist stats update during incremental scan
			fsys.Add("The Beatles/Help!/02 - The Night Before.mp3", help(track(2, "The Night Before")))
			fsys.Add("The Beatles/Help!/03 - You've Got to Hide Your Love Away.mp3", help(track(3, "You've Got to Hide Your Love Away")))

			// Do a quick scan (incremental)
			Expect(runScanner(ctx, false)).To(Succeed())

			By("Verifying artist stats were updated correctly")
			// Fetch the artist again to check updated stats
			artists, err = ds.Artist().GetAll(ctx, model.QueryOptions{
				Filters: sqlb.Eq{"name": "The Beatles"},
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(artists).To(HaveLen(1))
			updatedArtist := artists[0]

			// Should now have 1 album and 3 songs total
			// This is the key test - that artist stats are updated during quick scans
			Expect(updatedArtist.AlbumCount).To(Equal(1)) // 1 album
			Expect(updatedArtist.SongCount).To(Equal(3))  // 3 songs

			// Also verify that role-specific stats are updated (albumartist role)
			Expect(updatedArtist.Stats).To(HaveKey(model.RoleAlbumArtist))
			albumArtistStats := updatedArtist.Stats[model.RoleAlbumArtist]
			Expect(albumArtistStats.AlbumCount).To(Equal(1)) // 1 album
			Expect(albumArtistStats.SongCount).To(Equal(3))  // 3 songs
		})
	})

	Context("when the database is busy", func() {
		var busyDS *busyPersistDS
		BeforeEach(func() {
			// Many folders, so a scan that gives up early leaves some of them unvisited
			album := template(_t{"albumartist": "Artist", "album": "Album"})
			files := fstest.MapFS{}
			for i := range 30 {
				files[fmt.Sprintf("Artist/Part %02d/%02d - Song.mp3", i, i+1)] = album(track(i+1, fmt.Sprintf("Song %02d", i+1)))
			}
			createFS(files)
			busyDS = &busyPersistDS{DataStore: ds}
			s = scanner.New(ctx, busyDS, events.NoopBroker(),
				playlists.NewPlaylists(busyDS, artwork.NewUploader(busyDS)), metrics.NewNoopInstance())
		})

		It("gives up and stops walking the library when the database stays busy", func() {
			busyDS.failures.Store(1000)

			Expect(runScanner(ctx, true)).To(MatchError(ContainSubstring("database is locked")))

			Expect(spy.cursorCalls.Load()).To(BeNumerically("<", 30))
		})

		It("does not mark unvisited folders missing when the scan gives up", func() {
			Expect(runScanner(ctx, true)).To(Succeed())
			busyDS.failures.Store(1000)

			Expect(runScanner(ctx, true)).ToNot(Succeed())

			Expect(ds.Folder().CountAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"missing": true}})).To(BeZero())
			Expect(ds.MediaFile().CountAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"missing": true}})).To(BeZero())
		})
	})
})

// busyPersistDS fails the scanner's folder saves with SQLITE_BUSY, as if WithTxRetry ran out of retries.
type busyPersistDS struct {
	model.DataStore
	failures atomic.Int32
}

func (b *busyPersistDS) WithTxRetry(ctx context.Context, block func(context.Context, model.DataStore) error, label ...string) error {
	if len(label) > 0 && label[0] == "scanner: persist changes" && b.failures.Add(-1) >= 0 {
		return sqlite3.Error{Code: sqlite3.ErrBusy}
	}
	return b.DataStore.WithTxRetry(ctx, block, label...)
}

func createFindByPath(ctx context.Context, ds model.DataStore) func(string) (*model.MediaFile, error) {
	return func(path string) (*model.MediaFile, error) {
		list, err := ds.MediaFile().FindByPaths(ctx, []string{path})
		if err != nil {
			return nil, err
		}
		if len(list) == 0 {
			return nil, model.ErrNotFound
		}
		return &list[0], nil
	}
}

// scannerSpy fails GetMissingAndMatching or one library's Get, or skips GC on demand, and records cursor reads and artist stats refreshes.
type scannerSpy struct {
	getMissingAndMatchingErr error
	failLibraryGetID         int
	cursorCalls              atomic.Int32
	refreshStatsCalls        []bool
	skipGC                   bool
}

type scannerSpyDS struct {
	model.DataStore
	spy *scannerSpy
}

func (d *scannerSpyDS) MediaFile() model.MediaFileRepository {
	return &spyMediaFileRepo{MediaFileRepository: d.DataStore.MediaFile(), spy: d.spy}
}

func (d *scannerSpyDS) GC(ctx context.Context, libraryIDs ...int) error {
	if d.spy.skipGC {
		return nil
	}
	return d.DataStore.GC(ctx, libraryIDs...)
}

func (d *scannerSpyDS) Library() model.LibraryRepository {
	return &spyLibraryRepo{LibraryRepository: d.DataStore.Library(), spy: d.spy}
}

type spyLibraryRepo struct {
	model.LibraryRepository
	spy *scannerSpy
}

func (r *spyLibraryRepo) Get(ctx context.Context, id int) (*model.Library, error) {
	if r.spy.failLibraryGetID != 0 && id == r.spy.failLibraryGetID {
		return nil, errors.New("library get failed")
	}
	return r.LibraryRepository.Get(ctx, id)
}

func (d *scannerSpyDS) Artist() model.ArtistRepository {
	return &spyArtistRepo{ArtistRepository: d.DataStore.Artist(), spy: d.spy}
}

type spyMediaFileRepo struct {
	model.MediaFileRepository
	spy *scannerSpy
}

func (m *spyMediaFileRepo) GetCursor(ctx context.Context, options ...model.QueryOptions) (model.MediaFileCursor, error) {
	m.spy.cursorCalls.Add(1)
	return m.MediaFileRepository.GetCursor(ctx, options...)
}

func (m *spyMediaFileRepo) GetMissingAndMatching(ctx context.Context, libId int) (model.MediaFileCursor, error) {
	if m.spy.getMissingAndMatchingErr != nil {
		return nil, m.spy.getMissingAndMatchingErr
	}
	return m.MediaFileRepository.GetMissingAndMatching(ctx, libId)
}

type spyArtistRepo struct {
	model.ArtistRepository
	spy *scannerSpy
}

func (m *spyArtistRepo) RefreshStats(ctx context.Context, allArtists bool) (int64, error) {
	m.spy.refreshStatsCalls = append(m.spy.refreshStatsCalls, allArtists)
	return m.ArtistRepository.RefreshStats(ctx, allArtists)
}
