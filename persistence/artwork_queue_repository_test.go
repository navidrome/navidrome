package persistence

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("ArtworkQueueRepository", func() {
	var repo model.ArtworkQueueRepository
	var ctx context.Context

	item := func(kind, id string, prio int) model.ArtworkQueueItem {
		return model.ArtworkQueueItem{ItemKind: kind, ItemID: id,
			ImageType: model.ImageTypePrimary, Priority: prio}
	}

	// Writes the post-failure state directly: the production path, MarkFailedIfUnchanged, needs
	// a retry_at only a dequeue can hand it.
	backOff := func(kind, id string, retryAt time.Time) {
		GinkgoHelper()
		r := repo.(*artworkQueueRepository)
		_, err := r.executeSQL(ctx, sqlb.Update(r.tableName).
			Set("attempts", sqlb.Expr("attempts + 1")).
			Set("retry_at", retryAt).
			Where(sqlb.Eq{"item_kind": kind, "item_id": id, "image_type": model.ImageTypePrimary}))
		Expect(err).ToNot(HaveOccurred())
	}

	// eventuallyDequeued allows the 1 ms a reset in the same millisecond as the prior retry_at adds.
	eventuallyDequeued := func() []model.ArtworkQueueItem {
		GinkgoHelper()
		var got []model.ArtworkQueueItem
		Eventually(func(g Gomega) {
			var err error
			got, err = repo.DequeueBatch(ctx, 10)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(got).ToNot(BeEmpty())
		}).Should(Succeed())
		return got
	}

	// staleSettlesLost runs a worker's dequeue and settle around reset many times, so some resets land
	// in the same millisecond as the enqueue, and counts the rows the stale settle deleted.
	staleSettlesLost := func(reset func(id string) error) int {
		GinkgoHelper()
		lost := 0
		for i := range 100 {
			id := fmt.Sprintf("s%d", i)
			Expect(repo.Enqueue(ctx, item("mf", id, model.ArtworkPriorityBump))).To(Succeed())
			seen, err := repo.Get(ctx, model.KindMediaFileArtwork, id, model.ImageTypePrimary)
			Expect(err).ToNot(HaveOccurred())
			Expect(reset(id)).To(Succeed())
			Expect(repo.DeleteIfUnchanged(ctx, "mf", id, model.ImageTypePrimary, seen.RetryAt)).To(Succeed())
			if _, err := repo.Get(ctx, model.KindMediaFileArtwork, id, model.ImageTypePrimary); errors.Is(err, model.ErrNotFound) {
				lost++
			}
		}
		return lost
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		clearArtworkTables(ctx)
		DeferCleanup(clearArtworkTables)
		repo = newSQLStore(testDB()).ArtworkQueue()
	})

	It("enqueues and dequeues by priority then FIFO", func() {
		Expect(repo.Enqueue(ctx, item("al", "low", model.ArtworkPriorityBackfill))).To(Succeed())
		Expect(repo.Enqueue(ctx, item("ar", "high", model.ArtworkPriorityBump))).To(Succeed())

		got, err := repo.DequeueBatch(ctx, 10)
		Expect(err).ToNot(HaveOccurred())
		Expect(got).To(HaveLen(2))
		Expect(got[0].ItemID).To(Equal("high"))
	})

	It("dequeues the given kinds by priority across kinds, up to the batch size", func() {
		Expect(repo.Enqueue(ctx, item("al", "low", model.ArtworkPriorityBackfill))).To(Succeed())
		Expect(repo.Enqueue(ctx, item("mf", "high", model.ArtworkPriorityBump))).To(Succeed())
		Expect(repo.Enqueue(ctx, item("pl", "mid", model.ArtworkPriorityScan))).To(Succeed())
		Expect(repo.Enqueue(ctx, item("ar", "other kind", model.ArtworkPriorityBump))).To(Succeed())

		got, err := repo.DequeueBatch(ctx, 2, "al", "mf", "pl")
		Expect(err).ToNot(HaveOccurred())
		Expect(got).To(HaveExactElements(HaveField("ItemID", "high"), HaveField("ItemID", "mid")))
	})

	It("dequeues each item once when a kind is repeated", func() {
		Expect(repo.Enqueue(ctx, item("al", "album", model.ArtworkPriorityBump))).To(Succeed())
		Expect(repo.Enqueue(ctx, item("mf", "track", model.ArtworkPriorityBackfill))).To(Succeed())

		got, err := repo.DequeueBatch(ctx, 2, "al", "al", "mf")
		Expect(err).ToNot(HaveOccurred())
		Expect(got).To(HaveExactElements(HaveField("ItemID", "album"), HaveField("ItemID", "track")))
	})

	DescribeTable("dequeues in index order, without sorting the queue",
		func(kinds ...string) {
			spy := &querySpy{DBTX: testDB()}
			_, err := newSQLStore(spy).ArtworkQueue().DequeueBatch(ctx, 16, kinds...)
			Expect(err).ToNot(HaveOccurred())

			plan, err := queryPlan(testDB(), spy.last().query, spy.last().args...)
			Expect(err).ToNot(HaveOccurred())
			Expect(plan).To(ContainElement(ContainSubstring("USING INDEX ix_artwork_queue_drain")))
			Expect(plan).ToNot(ContainElement(ContainSubstring("TEMP B-TREE")))
		},
		Entry("one kind", "ar"),
		Entry("several kinds", "al", "pl", "ra", "mf"),
	)

	It("Get returns a queued row, including one still backing off", func() {
		Expect(repo.Enqueue(ctx, item("ar", "g1", model.ArtworkPriorityScan))).To(Succeed())
		backOff("ar", "g1", time.Now().Add(time.Hour))

		got, err := repo.Get(ctx, model.KindArtistArtwork, "g1", model.ImageTypePrimary)
		Expect(err).ToNot(HaveOccurred())
		Expect(got.Priority).To(Equal(model.ArtworkPriorityScan))
		Expect(got.Attempts).To(Equal(1))
		Expect(got.RetryAt).To(BeTemporally(">", time.Now()))
	})

	It("Get reports ErrNotFound when the item is not queued", func() {
		_, err := repo.Get(ctx, model.KindArtistArtwork, "nope", model.ImageTypePrimary)
		Expect(err).To(MatchError(model.ErrNotFound))
	})

	It("keeps the higher priority on duplicate enqueue", func() {
		Expect(repo.Enqueue(ctx, item("al", "a1", model.ArtworkPriorityBump))).To(Succeed())
		Expect(repo.Enqueue(ctx, item("al", "a1", model.ArtworkPriorityBackfill))).To(Succeed())
		got := eventuallyDequeued()
		Expect(got).To(HaveLen(1))
		Expect(got[0].Priority).To(Equal(model.ArtworkPriorityBump))
	})

	It("EnqueuePreservingBackoff raises priority without resetting a backing-off row's retry_at", func() {
		Expect(repo.Enqueue(ctx, item("al", "b1", model.ArtworkPriorityScan))).To(Succeed())
		backOff("al", "b1", time.Now().Add(time.Hour))
		Expect(repo.DequeueBatch(ctx, 10)).To(BeEmpty())

		Expect(repo.EnqueuePreservingBackoff(ctx, item("al", "b1", model.ArtworkPriorityBump))).To(Succeed())
		Expect(repo.DequeueBatch(ctx, 10)).To(BeEmpty(), "bump must not reset retry_at")

		// Enqueue (scan/manual), by contrast, resets retry_at and makes it eligible now.
		Expect(repo.Enqueue(ctx, item("al", "b1", model.ArtworkPriorityScan))).To(Succeed())
		got := eventuallyDequeued()
		Expect(got).To(HaveLen(1))
		Expect(got[0].Priority).To(Equal(model.ArtworkPriorityBump), "bump's higher priority is preserved")
	})

	It("EnqueuePreservingBackoff inserts a brand-new row eligible immediately", func() {
		Expect(repo.EnqueuePreservingBackoff(ctx, item("ar", "n1", model.ArtworkPriorityBump))).To(Succeed())
		got, _ := repo.DequeueBatch(ctx, 10)
		Expect(got).To(HaveLen(1))
		Expect(got[0].ItemID).To(Equal("n1"))
	})

	It("hides failed items until retry_at", func() {
		Expect(repo.Enqueue(ctx, item("al", "f1", model.ArtworkPriorityScan))).To(Succeed())
		backOff("al", "f1", time.Now().Add(time.Hour))

		got, err := repo.DequeueBatch(ctx, 10)
		Expect(err).ToNot(HaveOccurred())
		Expect(got).To(BeEmpty())

		backOff("al", "f1", time.Now().Add(-time.Minute))
		got, _ = repo.DequeueBatch(ctx, 10)
		Expect(got).To(HaveLen(1))
		Expect(got[0].Attempts).To(Equal(2))
	})

	It("MarkFailedIfUnchanged applies backoff only while retry_at is unchanged", func() {
		Expect(repo.Enqueue(ctx, item("al", "m1", model.ArtworkPriorityScan))).To(Succeed())
		// Anchor retry_at in the past so it can never collide with the re-enqueue's now.
		backOff("al", "m1", time.Now().Add(-time.Hour))
		got, err := repo.DequeueBatch(ctx, 10)
		Expect(err).ToNot(HaveOccurred())
		Expect(got).To(HaveLen(1))
		original := got[0].RetryAt

		// A concurrent scan re-enqueues, resetting retry_at to now.
		Expect(repo.Enqueue(ctx, item("al", "m1", model.ArtworkPriorityScan))).To(Succeed())

		future := time.Now().Add(48 * time.Hour)
		Expect(repo.MarkFailedIfUnchanged(ctx, "al", "m1", model.ImageTypePrimary, original, future, "[]")).To(Succeed())
		got, _ = repo.DequeueBatch(ctx, 10)
		Expect(got).To(HaveLen(1), "the fresh re-enqueue stays immediately eligible")
		Expect(got[0].Attempts).To(BeZero(), "re-enqueue clears attempts, and the stale failure must not bump them")
		current := got[0].RetryAt

		Expect(repo.MarkFailedIfUnchanged(ctx, "al", "m1", model.ImageTypePrimary, current, future, `[{"c":"read","o":"error"}]`)).To(Succeed())
		got, _ = repo.DequeueBatch(ctx, 10)
		Expect(got).To(BeEmpty(), "backed-off row is hidden until the future retry_at")
		all, _ := repo.Count(ctx)
		Expect(all).To(Equal(int64(1)))
	})

	It("Enqueue clears a prior lifecycle's failure trace; EnqueuePreservingBackoff keeps it", func() {
		// Fail an attempt so the queue row carries a failure trace.
		Expect(repo.Enqueue(ctx, item("al", "t1", model.ArtworkPriorityScan))).To(Succeed())
		backOff("al", "t1", time.Now().Add(-time.Hour))
		got, _ := repo.DequeueBatch(ctx, 10)
		Expect(got).To(HaveLen(1))
		future := time.Now().Add(48 * time.Hour)
		Expect(repo.MarkFailedIfUnchanged(ctx, "al", "t1", model.ImageTypePrimary, got[0].RetryAt, future, `[{"c":"read","o":"error"}]`)).To(Succeed())

		// A continuation of the same lifecycle must retain the trace.
		Expect(repo.EnqueuePreservingBackoff(ctx, item("al", "t1", model.ArtworkPriorityBump))).To(Succeed())
		kept, err := repo.Get(ctx, model.KindAlbumArtwork, "t1", model.ImageTypePrimary)
		Expect(err).ToNot(HaveOccurred())
		Expect(kept.Trace).To(Equal(`[{"c":"read","o":"error"}]`))

		// A fresh Enqueue resets attempts to 0, so the stale failure trace must be cleared with it.
		Expect(repo.Enqueue(ctx, item("al", "t1", model.ArtworkPriorityScan))).To(Succeed())
		fresh, err := repo.Get(ctx, model.KindAlbumArtwork, "t1", model.ImageTypePrimary)
		Expect(err).ToNot(HaveOccurred())
		Expect(fresh.Attempts).To(BeZero())
		Expect(fresh.Trace).To(Equal("[]"), "a fresh lifecycle has no last-attempt trace")
	})

	It("Enqueue makes a stale settle keep the row, even in the same millisecond as the first enqueue", func() {
		Expect(staleSettlesLost(func(id string) error {
			return repo.Enqueue(ctx, item("mf", id, model.ArtworkPriorityBump))
		})).To(BeZero())
	})

	It("Enqueue restarts the retry budget an existing row had spent", func() {
		Expect(repo.Enqueue(ctx, item("al", "e1", model.ArtworkPriorityScan))).To(Succeed())
		backOff("al", "e1", time.Now().Add(-time.Hour))
		stale := time.Now().Add(-48 * time.Hour)
		_, err := sqlb.Expr("UPDATE artwork_queue SET enqueued_at = ? WHERE item_id = 'e1'", stale).Exec(ctx, testDB())
		Expect(err).ToNot(HaveOccurred())

		Expect(repo.Enqueue(ctx, item("al", "e1", model.ArtworkPriorityScan))).To(Succeed())

		got, err := repo.DequeueBatch(ctx, 10)
		Expect(err).ToNot(HaveOccurred())
		Expect(got).To(HaveLen(1))
		Expect(got[0].EnqueuedAt).To(BeTemporally("~", time.Now(), time.Minute),
			"a re-request must not inherit a spent 12h window and give up on its first attempt")
		Expect(got[0].Attempts).To(BeZero())
	})

	Describe("RestartIfQueued", func() {
		It("makes a stale settle of the in-flight attempt keep the row", func() {
			Expect(repo.Enqueue(ctx, item("mf", "t1", model.ArtworkPriorityBump))).To(Succeed())
			// Anchor retry_at in the past so a coarse clock cannot give the restart the same value.
			backOff("mf", "t1", time.Now().Add(-time.Hour))
			seen, err := repo.DequeueBatch(ctx, 10)
			Expect(err).ToNot(HaveOccurred())
			Expect(seen).To(HaveLen(1))

			Expect(repo.RestartIfQueued(ctx, model.KindMediaFileArtwork, "t1")).To(Succeed())

			Expect(repo.DeleteIfUnchanged(ctx, "mf", "t1", model.ImageTypePrimary, seen[0].RetryAt)).To(Succeed())
			Expect(repo.Get(ctx, model.KindMediaFileArtwork, "t1", model.ImageTypePrimary)).ToNot(BeNil())
		})

		It("makes a stale settle keep the row, even in the same millisecond as the enqueue", func() {
			Expect(staleSettlesLost(func(id string) error {
				return repo.RestartIfQueued(ctx, model.KindMediaFileArtwork, id)
			})).To(BeZero())
		})

		It("makes a backing-off row eligible now, with a fresh retry budget", func() {
			Expect(repo.Enqueue(ctx, item("mf", "t2", model.ArtworkPriorityBump))).To(Succeed())
			seen, err := repo.DequeueBatch(ctx, 10)
			Expect(err).ToNot(HaveOccurred())
			Expect(seen).To(HaveLen(1))
			Expect(repo.MarkFailedIfUnchanged(ctx, "mf", "t2", model.ImageTypePrimary, seen[0].RetryAt,
				time.Now().Add(time.Hour), `[{"c":"read","o":"error"}]`)).To(Succeed())
			_, err = sqlb.Expr("UPDATE artwork_queue SET enqueued_at = ? WHERE item_id = 't2'", time.Now().Add(-48*time.Hour)).Exec(ctx, testDB())
			Expect(err).ToNot(HaveOccurred())
			Expect(repo.DequeueBatch(ctx, 10)).To(BeEmpty())

			Expect(repo.RestartIfQueued(ctx, model.KindMediaFileArtwork, "t2")).To(Succeed())

			got := eventuallyDequeued()
			Expect(got).To(HaveLen(1))
			Expect(got[0].Attempts).To(BeZero())
			Expect(got[0].Priority).To(Equal(model.ArtworkPriorityBump))
			Expect(got[0].EnqueuedAt).To(BeTemporally("~", time.Now(), time.Minute))
			restarted, err := repo.Get(ctx, model.KindMediaFileArtwork, "t2", model.ImageTypePrimary)
			Expect(err).ToNot(HaveOccurred())
			Expect(restarted.Trace).To(Equal("[]"))
		})

		It("queues nothing for an item that is not queued, or of another kind", func() {
			Expect(repo.Enqueue(ctx, item("al", "t3", model.ArtworkPriorityScan))).To(Succeed())
			backOff("al", "t3", time.Now().Add(time.Hour))

			Expect(repo.RestartIfQueued(ctx, model.KindMediaFileArtwork, "t3", "t4")).To(Succeed())

			Expect(repo.DequeueBatch(ctx, 10)).To(BeEmpty())
			Expect(repo.Count(ctx)).To(Equal(int64(1)))
		})
	})

	It("DeleteIfUnchanged deletes only while retry_at is unchanged", func() {
		Expect(repo.Enqueue(ctx, item("al", "d1", model.ArtworkPriorityScan))).To(Succeed())
		// Anchor retry_at in the past so it can never collide with the re-enqueue's now.
		backOff("al", "d1", time.Now().Add(-time.Hour))
		got, err := repo.DequeueBatch(ctx, 10)
		Expect(err).ToNot(HaveOccurred())
		Expect(got).To(HaveLen(1))
		original := got[0].RetryAt

		// A concurrent scan re-enqueues, resetting retry_at to now.
		Expect(repo.Enqueue(ctx, item("al", "d1", model.ArtworkPriorityScan))).To(Succeed())

		// Deleting with the stale retry_at is a no-op: the re-enqueued row survives.
		Expect(repo.DeleteIfUnchanged(ctx, "al", "d1", model.ImageTypePrimary, original)).To(Succeed())
		n, _ := repo.Count(ctx)
		Expect(n).To(Equal(int64(1)))

		got, _ = repo.DequeueBatch(ctx, 10)
		Expect(got).To(HaveLen(1))
		Expect(repo.DeleteIfUnchanged(ctx, "al", "d1", model.ImageTypePrimary, got[0].RetryAt)).To(Succeed())
		n, _ = repo.Count(ctx)
		Expect(n).To(BeZero())
	})

	It("purges queue rows whose entity no longer exists, per kind", func() {
		Expect(repo.Enqueue(ctx,
			item("al", albumSgtPeppers.ID, model.ArtworkPriorityScan),
			item("al", "no-such-album", model.ArtworkPriorityScan),
			item("ar", artistKraftwerk.ID, model.ArtworkPriorityScan),
			item("ar", "no-such-artist", model.ArtworkPriorityScan),
			item("pl", plsBest.ID, model.ArtworkPriorityScan),
			item("pl", "no-such-playlist", model.ArtworkPriorityScan),
			item("ra", radioWithHomePage.ID, model.ArtworkPriorityScan),
			item("ra", "no-such-radio", model.ArtworkPriorityScan),
			item("mf", songDayInALife.ID, model.ArtworkPriorityScan),
			item("mf", "no-such-mediafile", model.ArtworkPriorityScan),
		)).To(Succeed())

		purged, err := repo.PurgeDangling(ctx)
		Expect(err).ToNot(HaveOccurred())
		Expect(purged).To(Equal(int64(5)))

		got, _ := repo.DequeueBatch(ctx, 100)
		ids := slice.Map(got, func(it model.ArtworkQueueItem) string { return it.ItemID })
		Expect(ids).To(ConsistOf(albumSgtPeppers.ID, artistKraftwerk.ID, plsBest.ID, radioWithHomePage.ID, songDayInALife.ID))
	})

	It("enqueues entities that have no item_artwork row at all", func() {
		awRepo := newSQLStore(testDB()).Artwork()
		Expect(awRepo.PutItemArtwork(ctx, &model.ItemArtwork{ItemKind: "al", ItemID: albumSgtPeppers.ID, ImageType: model.ImageTypePrimary, Hash: "hX", AttemptedAt: time.Now()})).To(Succeed())
		Expect(awRepo.PutItemArtwork(ctx, &model.ItemArtwork{ItemKind: "al", ItemID: albumAbbeyRoad.ID, ImageType: model.ImageTypePrimary, Hash: "", AttemptedAt: time.Now()})).To(Succeed())

		n, err := repo.EnqueueAllMissing(ctx, model.KindAlbumArtwork, model.ArtworkPriorityRecheck)
		Expect(err).ToNot(HaveOccurred())
		Expect(n).To(BeNumerically(">=", 1))

		got, err := repo.DequeueBatch(ctx, 1000)
		Expect(err).ToNot(HaveOccurred())
		ids := make([]string, 0, len(got))
		for _, it := range got {
			Expect(it.ItemKind).To(Equal("al"))
			Expect(it.Priority).To(Equal(model.ArtworkPriorityRecheck))
			ids = append(ids, it.ItemID)
		}
		Expect(ids).To(ContainElement(albumRadioactivity.ID), "an album with no row must be enqueued")
		Expect(ids).ToNot(ContainElement(albumSgtPeppers.ID), "a resolved album must not be re-enqueued")
		Expect(ids).ToNot(ContainElement(albumAbbeyRoad.ID), "an absent-state album must not be enqueued as missing")
	})

	It("EnqueueIfMissing skips items that already have an item_artwork row", func() {
		awRepo := newSQLStore(testDB()).Artwork()
		Expect(awRepo.PutItemArtwork(ctx, &model.ItemArtwork{ItemKind: "al", ItemID: "resolved", ImageType: model.ImageTypePrimary, Hash: "hX", AttemptedAt: time.Now()})).To(Succeed())
		Expect(awRepo.PutItemArtwork(ctx, &model.ItemArtwork{ItemKind: "al", ItemID: "absent", ImageType: model.ImageTypePrimary, Hash: "", AttemptedAt: time.Now()})).To(Succeed())

		Expect(repo.EnqueueIfMissing(ctx,
			item("al", "resolved", model.ArtworkPriorityScan),
			item("al", "absent", model.ArtworkPriorityScan),
			item("al", "brandnew", model.ArtworkPriorityScan),
		)).To(Succeed())

		got, err := repo.DequeueBatch(ctx, 100)
		Expect(err).ToNot(HaveOccurred())
		ids := slice.Map(got, func(it model.ArtworkQueueItem) string { return it.ItemID })
		Expect(ids).To(ConsistOf("brandnew"), "only an item with no state row may be enqueued")
	})

	It("EnqueueIfMissing leaves an already-queued row untouched", func() {
		Expect(repo.Enqueue(ctx, item("al", "queued", model.ArtworkPriorityBump))).To(Succeed())

		Expect(repo.EnqueueIfMissing(ctx, item("al", "queued", model.ArtworkPriorityScan))).To(Succeed())

		got, _ := repo.DequeueBatch(ctx, 100)
		Expect(got).To(HaveLen(1))
		Expect(got[0].Priority).To(Equal(model.ArtworkPriorityBump), "the existing priority must survive")
	})

	Describe("EnqueueBySource", func() {
		BeforeEach(func() {
			artRepo := newSQLStore(testDB()).Artwork()
			for _, ia := range []model.ItemArtwork{
				{ItemKind: "ar", ItemID: "ar1", ImageType: model.ImageTypePrimary, Hash: "h1", Source: "external:deezer"},
				{ItemKind: "ar", ItemID: "ar2", ImageType: model.ImageTypePrimary, Hash: "h2", Source: "external:lastfm"},
				{ItemKind: "ar", ItemID: "ar3", ImageType: model.ImageTypePrimary, Hash: "", Source: ""},
				{ItemKind: "al", ItemID: "al1", ImageType: model.ImageTypePrimary, Hash: "h4", Source: "external:deezer"},
			} {
				Expect(artRepo.PutItemArtwork(ctx, &ia)).To(Succeed())
			}
		})

		It("enqueues only the matching source within the kind", func() {
			n, err := repo.EnqueueBySource(ctx, model.KindArtistArtwork, []string{"external:deezer"}, model.ArtworkPriorityRecheck)
			Expect(err).ToNot(HaveOccurred())
			Expect(n).To(Equal(int64(1)), "al1 is a different kind and must not be touched")

			got, err := repo.DequeueBatch(ctx, 10)
			Expect(err).ToNot(HaveOccurred())
			Expect(slice.Map(got, func(it model.ArtworkQueueItem) string { return it.ItemID })).To(ConsistOf("ar1"))
		})

		It("treats the empty source as absent", func() {
			n, err := repo.EnqueueBySource(ctx, model.KindArtistArtwork, []string{""}, model.ArtworkPriorityRecheck)
			Expect(err).ToNot(HaveOccurred())
			Expect(n).To(Equal(int64(1)))

			got, _ := repo.DequeueBatch(ctx, 10)
			Expect(slice.Map(got, func(it model.ArtworkQueueItem) string { return it.ItemID })).To(ConsistOf("ar3"))
		})

		It("enqueues every source when none is given", func() {
			n, err := repo.EnqueueBySource(ctx, model.KindArtistArtwork, nil, model.ArtworkPriorityRecheck)
			Expect(err).ToNot(HaveOccurred())
			Expect(n).To(Equal(int64(3)))
		})

		It("leaves the current artwork state in place", func() {
			_, err := repo.EnqueueBySource(ctx, model.KindArtistArtwork, []string{"external:deezer"}, model.ArtworkPriorityRecheck)
			Expect(err).ToNot(HaveOccurred())

			artRepo := newSQLStore(testDB()).Artwork()
			ia, err := artRepo.GetItemArtwork(ctx, model.KindArtistArtwork, "ar1", model.ImageTypePrimary)
			Expect(err).ToNot(HaveOccurred())
			Expect(ia.Hash).To(Equal("h1"), "the current image must survive until it is replaced")
			Expect(ia.Source).To(Equal("external:deezer"))
		})

		It("does not disturb an already-queued row", func() {
			Expect(repo.Enqueue(ctx, item("ar", "ar1", model.ArtworkPriorityBump))).To(Succeed())

			n, err := repo.EnqueueBySource(ctx, model.KindArtistArtwork, []string{"external:deezer"}, model.ArtworkPriorityRecheck)
			Expect(err).ToNot(HaveOccurred())
			Expect(n).To(BeZero())

			got, _ := repo.DequeueBatch(ctx, 10)
			Expect(got).To(HaveLen(1))
			Expect(got[0].Priority).To(Equal(model.ArtworkPriorityBump))
		})

		It("counts without enqueueing", func() {
			n, err := repo.CountBySource(ctx, model.KindArtistArtwork, []string{"external:deezer"})
			Expect(err).ToNot(HaveOccurred())
			Expect(n).To(Equal(int64(1)))

			queued, err := repo.Count(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(queued).To(BeZero(), "CountBySource must not enqueue")
		})

		It("lists the distinct sources in use by a kind", func() {
			Expect(repo.SourcesInUse(ctx, model.KindArtistArtwork)).To(ConsistOf("", "external:deezer", "external:lastfm"))
			Expect(repo.SourcesInUse(ctx, model.KindAlbumArtwork)).To(ConsistOf("external:deezer"))
			Expect(repo.SourcesInUse(ctx, model.KindRadioArtwork)).To(BeEmpty())
		})
	})

	It("does not disturb an already-queued entity when enqueueing missing rows", func() {
		Expect(repo.Enqueue(ctx, item("al", albumRadioactivity.ID, model.ArtworkPriorityBump))).To(Succeed())

		_, err := repo.EnqueueAllMissing(ctx, model.KindAlbumArtwork, model.ArtworkPriorityRecheck)
		Expect(err).ToNot(HaveOccurred())

		got, _ := repo.DequeueBatch(ctx, 1000)
		var count int
		for _, it := range got {
			if it.ItemID == albumRadioactivity.ID {
				count++
				Expect(it.Priority).To(Equal(model.ArtworkPriorityBump), "existing bump priority must survive")
			}
		}
		Expect(count).To(Equal(1), "the already-queued row must not be duplicated")
	})

	Describe("status counters", func() {
		It("groups queue rows by kind and priority", func() {
			Expect(repo.Enqueue(ctx, item("ar", "a1", model.ArtworkPriorityBackfill))).To(Succeed())
			Expect(repo.Enqueue(ctx, item("ar", "a2", model.ArtworkPriorityBackfill))).To(Succeed())
			Expect(repo.Enqueue(ctx, item("ar", "a3", model.ArtworkPriorityBump))).To(Succeed())
			Expect(repo.Enqueue(ctx, item("al", "b1", model.ArtworkPriorityScan))).To(Succeed())

			Expect(repo.CountQueued(ctx, nil, nil)).To(ConsistOf(
				model.ArtworkQueueStat{ItemKind: "ar", Priority: model.ArtworkPriorityBackfill, Count: 2},
				model.ArtworkQueueStat{ItemKind: "ar", Priority: model.ArtworkPriorityBump, Count: 1},
				model.ArtworkQueueStat{ItemKind: "al", Priority: model.ArtworkPriorityScan, Count: 1},
			))
		})

		It("selects only the absent states that gave up, not those a source answered", func() {
			awRepo := newSQLStore(testDB()).Artwork()
			for _, ia := range []model.ItemArtwork{
				{ItemKind: "ar", ItemID: "gaveup", ImageType: model.ImageTypePrimary, LastFailure: "[]"},
				{ItemKind: "ar", ItemID: "toldno", ImageType: model.ImageTypePrimary},
				{ItemKind: "ar", ItemID: "hasart", ImageType: model.ImageTypePrimary, Hash: "hX", LastFailure: "[]"},
			} {
				Expect(awRepo.PutItemArtwork(ctx, &ia)).To(Succeed())
			}

			Expect(repo.CountBySource(ctx, model.KindArtistArtwork, []string{model.ArtworkSourceFailed})).To(Equal(int64(1)),
				"an item still serving art is not absent, however its last attempt went")

			// A later success rewrites the row, clearing the record.
			Expect(awRepo.PutItemArtwork(ctx, &model.ItemArtwork{ItemKind: "ar", ItemID: "gaveup",
				ImageType: model.ImageTypePrimary, Hash: "hZ"})).To(Succeed())
			Expect(repo.CountBySource(ctx, model.KindArtistArtwork, []string{model.ArtworkSourceFailed})).To(Equal(int64(0)))
		})

		It("unions the failed pseudo-source with a real one, so absent plus failed is just absent", func() {
			awRepo := newSQLStore(testDB()).Artwork()
			for _, ia := range []model.ItemArtwork{
				{ItemKind: "ar", ItemID: "gaveup", ImageType: model.ImageTypePrimary, LastFailure: "[]"},
				{ItemKind: "ar", ItemID: "toldno", ImageType: model.ImageTypePrimary},
				{ItemKind: "ar", ItemID: "folder", ImageType: model.ImageTypePrimary, Hash: "hX", Source: "folder"},
			} {
				Expect(awRepo.PutItemArtwork(ctx, &ia)).To(Succeed())
			}
			failedAndAbsent := []string{model.ArtworkSourceFailed, ""}
			Expect(repo.CountBySource(ctx, model.KindArtistArtwork, failedAndAbsent)).To(Equal(int64(2)),
				"failed is a subset of absent, so asking for both is asking for absent")
			Expect(repo.CountBySource(ctx, model.KindArtistArtwork, []string{model.ArtworkSourceFailed, "folder"})).
				To(Equal(int64(2)), "a pseudo-source and a stored source combine as a union")
		})
	})

	Describe("PurgeQueued", func() {
		queuedIDs := func() []string {
			GinkgoHelper()
			got, err := repo.DequeueBatch(ctx, 100)
			Expect(err).ToNot(HaveOccurred())
			return slice.Map(got, func(it model.ArtworkQueueItem) string { return it.ItemID })
		}

		BeforeEach(func() {
			Expect(repo.Enqueue(ctx,
				item("ar", "ar-backfill", model.ArtworkPriorityBackfill),
				item("ar", "ar-bump", model.ArtworkPriorityBump),
				item("al", "al-backfill", model.ArtworkPriorityBackfill),
				item("mf", "mf-scan", model.ArtworkPriorityScan),
			)).To(Succeed())
		})

		// CountQueued feeds the preview and PurgeQueued does the delete; they share one filter, so
		// every selection must count exactly what it deletes.
		DescribeTable("selects the same rows to count and to delete",
			func(kinds []model.Kind, priorities []int, deleted int, remaining []string) {
				counted, err := repo.CountQueued(ctx, kinds, priorities)
				Expect(err).ToNot(HaveOccurred())
				var total int64
				for _, s := range counted {
					total += s.Count
				}
				Expect(total).To(BeNumerically("==", deleted), "the preview must match the delete")

				Expect(repo.PurgeQueued(ctx, kinds, priorities)).To(BeNumerically("==", deleted))
				Expect(queuedIDs()).To(ConsistOf(remaining))
			},
			Entry("only the given kinds", []model.Kind{model.KindArtistArtwork}, nil,
				2, []string{"al-backfill", "mf-scan"}),
			Entry("only the given priorities", nil, []int{model.ArtworkPriorityBackfill},
				2, []string{"ar-bump", "mf-scan"}),
			Entry("the intersection of both", []model.Kind{model.KindArtistArtwork}, []int{model.ArtworkPriorityBackfill},
				1, []string{"ar-bump", "al-backfill", "mf-scan"}),
			Entry("everything, when neither filter is given", nil, nil,
				4, []string{}),
			Entry("several kinds and priorities at once",
				[]model.Kind{model.KindArtistArtwork, model.KindMediaFileArtwork},
				[]int{model.ArtworkPriorityBackfill, model.ArtworkPriorityScan},
				2, []string{"ar-bump", "al-backfill"}),
			Entry("nothing, leaving the queue alone", []model.Kind{model.KindPlaylistArtwork}, nil,
				0, []string{"ar-backfill", "ar-bump", "al-backfill", "mf-scan"}),
		)

		It("deletes a row that is still backing off", func() {
			backOff("ar", "ar-bump", time.Now().Add(time.Hour))

			Expect(repo.PurgeQueued(ctx, []model.Kind{model.KindArtistArtwork}, nil)).To(BeNumerically("==", 2))
			Expect(repo.Get(ctx, model.KindArtistArtwork, "ar-bump", model.ImageTypePrimary)).
				Error().To(MatchError(model.ErrNotFound))
		})

		// A WHERE clause, even one that matches everything, costs SQLite its truncate optimization
		// and turns `artwork cancel --all` into a full scan of the queue.
		It("adds no conditions at all for an empty filter", func() {
			Expect(artworkQueueFilter(nil, nil)).To(BeEmpty())
			Expect(artworkQueueFilter([]model.Kind{model.KindArtistArtwork}, nil)).To(HaveLen(1))
			Expect(artworkQueueFilter(nil, []int{model.ArtworkPriorityBump})).To(HaveLen(1))
			Expect(artworkQueueFilter([]model.Kind{model.KindArtistArtwork}, []int{model.ArtworkPriorityBump})).
				To(HaveLen(2))
		})
	})
})
