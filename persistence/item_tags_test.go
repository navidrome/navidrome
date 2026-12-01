package persistence

import (
	"context"
	"database/sql"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/db/sqlrun"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("item genre tag indexes", func() {
	var conn *sql.DB
	var mr model.MediaFileRepository
	var ar model.AlbumRepository
	var rock, jazz model.Tag
	var ctx context.Context

	BeforeEach(func() {
		ctx = request.WithUser(GinkgoT().Context(), model.User{ID: "userid"})
		conn = GetDB()
		mr = NewMediaFileRepository(conn)
		ar = NewAlbumRepository(conn)
		// Test-only genre values, so they can't collide with the golden fixtures.
		rock = model.NewTag(model.TagGenre, "GenreIdxRock")
		jazz = model.NewTag(model.TagGenre, "GenreIdxJazz")
		// The join tables FK to tag(id); the scanner adds tags before saving items.
		Expect(NewTagRepository(conn).Add(ctx, 1, rock, jazz)).To(Succeed())
		// The suite shares one golden DB with no per-test restore, so undo the rows we add
		// (media_file/album deletes cascade to the *_tags join rows; tag deletes cascade too).
		DeferCleanup(func() {
			_, _ = sqlrun.Exec(ctx, conn, sqlb.Expr("DELETE FROM media_file WHERE id LIKE 'mf-%'"))
			_, _ = sqlrun.Exec(ctx, conn, sqlb.Expr("DELETE FROM album WHERE id LIKE 'al-%'"))
			_, _ = sqlrun.Exec(ctx, conn, sqlb.Expr("DELETE FROM tag WHERE id=? OR id=?", rock.ID, jazz.ID))
		})
	})

	tagIDsFor := func(table, col sqlb.SQL, id string) []string {
		var rows []struct {
			TagID string `db:"tag_id"`
		}
		err := sqlrun.All(ctx, conn, sqlb.Expr("SELECT tag_id FROM "+table+" WHERE "+col+"=?", id), &rows)
		Expect(err).ToNot(HaveOccurred())
		ids := make([]string, len(rows))
		for i, r := range rows {
			ids[i] = r.TagID
		}
		return ids
	}

	Describe("media files", func() {
		It("writes a media_file_tags row for each genre when the track is saved", func() {
			mf := model.MediaFile{ID: "mf-g1", LibraryID: 1, Path: "/m/g1.mp3", Title: "G1",
				Tags: model.Tags{model.TagGenre: []string{rock.TagValue, jazz.TagValue}}}
			Expect(mr.Put(ctx, &mf)).To(Succeed())
			Expect(tagIDsFor("media_file_tags", "media_file_id", "mf-g1")).To(ConsistOf(rock.ID, jazz.ID))
		})

		It("replaces the rows when the genres change", func() {
			mf := model.MediaFile{ID: "mf-g2", LibraryID: 1, Path: "/m/g2.mp3", Title: "G2",
				Tags: model.Tags{model.TagGenre: []string{rock.TagValue}}}
			Expect(mr.Put(ctx, &mf)).To(Succeed())
			mf.Tags = model.Tags{model.TagGenre: []string{jazz.TagValue}}
			Expect(mr.Put(ctx, &mf)).To(Succeed())
			Expect(tagIDsFor("media_file_tags", "media_file_id", "mf-g2")).To(ConsistOf(jazz.ID))
		})

		It("clears the rows when all genres are removed", func() {
			mf := model.MediaFile{ID: "mf-g3", LibraryID: 1, Path: "/m/g3.mp3", Title: "G3",
				Tags: model.Tags{model.TagGenre: []string{rock.TagValue}}}
			Expect(mr.Put(ctx, &mf)).To(Succeed())
			mf.Tags = model.Tags{}
			Expect(mr.Put(ctx, &mf)).To(Succeed())
			Expect(tagIDsFor("media_file_tags", "media_file_id", "mf-g3")).To(BeEmpty())
		})
	})

	Describe("albums", func() {
		It("writes an album_tags row for each genre when the album is saved", func() {
			al := model.Album{ID: "al-g1", LibraryID: 1, Name: "AG1",
				Tags: model.Tags{model.TagGenre: []string{rock.TagValue, jazz.TagValue}}}
			Expect(ar.Put(ctx, &al)).To(Succeed())
			Expect(tagIDsFor("album_tags", "album_id", "al-g1")).To(ConsistOf(rock.ID, jazz.ID))
		})
	})

	// The native (REST) API filters by genre_id; it must resolve through the join table too.
	Describe("native genre_id filter", func() {
		It("filters media files by genre_id", func() {
			mf := model.MediaFile{ID: "mf-nat1", LibraryID: 1, Path: "/m/nat1.mp3", Title: "Nat1",
				Tags: model.Tags{model.TagGenre: []string{rock.TagValue}}}
			Expect(mr.Put(ctx, &mf)).To(Succeed())
			res, err := mr.ReadAll(ctx, rest.QueryOptions{Filters: map[string]any{"genre_id": rock.ID}})
			Expect(err).ToNot(HaveOccurred())
			Expect(res).To(ContainElement(HaveField("ID", "mf-nat1")))
		})

		It("filters albums by genre_id", func() {
			al := model.Album{ID: "al-nat1", LibraryID: 1, Name: "ANat1",
				Tags: model.Tags{model.TagGenre: []string{rock.TagValue}}}
			Expect(ar.Put(ctx, &al)).To(Succeed())
			res, err := ar.ReadAll(ctx, rest.QueryOptions{Filters: map[string]any{"genre_id": rock.ID}})
			Expect(err).ToNot(HaveOccurred())
			Expect(res).To(ContainElement(HaveField("ID", "al-nat1")))
		})
	})
})
