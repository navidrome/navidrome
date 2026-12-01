package persistence

import (
	"context"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/db/sqlrun"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("ScrobbleRepository", func() {
	var repo model.ScrobbleRepository
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	Describe("RecordScrobble", func() {
		var fileID string
		var userID string
		var rawRepo sqlRepository

		BeforeEach(func() {
			fileID = id.NewRandom()
			userID = id.NewRandom()
			ctx = request.WithUser(log.NewContext(ctx), model.User{ID: userID, UserName: "johndoe", IsAdmin: true})
			db := GetDB()
			repo = NewScrobbleRepository(db)

			rawRepo = sqlRepository{
				tableName: "scrobbles",
				db:        db,
			}
		})

		AfterEach(func() {
			_, _ = sqlrun.Exec(ctx, rawRepo.db, sqlb.Delete("scrobbles").Where(sqlb.Eq{"media_file_id": fileID}))
			_, _ = sqlrun.Exec(ctx, rawRepo.db, sqlb.Delete("media_file").Where(sqlb.Eq{"id": fileID}))
			_, _ = sqlrun.Exec(ctx, rawRepo.db, sqlb.Delete("user").Where(sqlb.Eq{"id": userID}))
		})

		It("records a scrobble event", func() {
			submissionTime := time.Now().UTC()

			// Insert User
			_, err := sqlrun.Exec(ctx, rawRepo.db, sqlb.Insert("user").SetMap(map[sqlb.SQL]any{
				"id":         userID,
				"user_name":  "user",
				"password":   "pw",
				"created_at": time.Now(),
				"updated_at": time.Now(),
			}))
			Expect(err).ToNot(HaveOccurred())

			// Insert MediaFile
			_, err = sqlrun.Exec(ctx, rawRepo.db, sqlb.Insert("media_file").SetMap(map[sqlb.SQL]any{
				"id":         fileID,
				"path":       "path",
				"created_at": time.Now(),
				"updated_at": time.Now(),
			}))
			Expect(err).ToNot(HaveOccurred())

			err = repo.RecordScrobble(ctx, fileID, submissionTime)
			Expect(err).ToNot(HaveOccurred())

			// Verify insertion
			var scrobble struct {
				MediaFileID    string `db:"media_file_id"`
				UserID         string `db:"user_id"`
				SubmissionTime int64  `db:"submission_time"`
			}
			err = sqlrun.One(ctx, rawRepo.db, sqlb.Select("*").From("scrobbles").
				Where(sqlb.Eq{"media_file_id": fileID, "user_id": userID}),
				&scrobble)
			Expect(err).ToNot(HaveOccurred())
			Expect(scrobble.MediaFileID).To(Equal(fileID))
			Expect(scrobble.UserID).To(Equal(userID))
			Expect(scrobble.SubmissionTime).To(Equal(submissionTime.Unix()))
		})
	})

	Context("admin user (id userid)", func() {
		BeforeEach(func() {
			ctx = request.WithUser(log.NewContext(ctx), adminUser)
			repo = NewScrobbleRepository(GetDB())
		})

		Describe("Count", func() {
			It("Returns the number of scrobbles in the DB for admin user", func() {
				Expect(repo.CountAll(ctx)).To(Equal(int64(2)))
			})

			It("returns scrobbles in a range", func() {
				Expect(repo.CountAll(ctx, model.QueryOptions{Filters: sqlb.LtOrEq{"submission_time": 1}})).To(Equal(int64(1)))
			})
		})

		Describe("Get", func() {
			It("returns an existing scrobble for the user", func() {
				scrobble, err := repo.Get(ctx, "1")
				Expect(err).ToNot(HaveOccurred())
				Expect(scrobble.ID).To(Equal(int64(1)))
				Expect(scrobble.MediaFileID).To(Equal("1001"))
				Expect(scrobble.SubmissionTime).To(Equal(firstScrobble.SubmissionTime))

			})

			It("does not return a scrobble that exists for another user", func() {
				_, err := repo.Get(ctx, "2")
				Expect(err).To(MatchError(model.ErrNotFound))
			})

			It("does not return a scrobble that does not exist", func() {
				_, err := repo.Get(ctx, "444")
				Expect(err).To(MatchError(model.ErrNotFound))
			})
		})

		Describe("GetAll", func() {
			It("returns all scrobbles in reverse order", func() {
				scrobbles, err := repo.GetAll(ctx, model.QueryOptions{
					Sort:  "submission_time",
					Order: "DESC",
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(scrobbles).To(HaveLen(2))

				Expect(scrobbles[0].ID).To(Equal(int64(3)))
				Expect(scrobbles[0].MediaFileID).To(Equal("1002"))
				Expect(scrobbles[0].SubmissionTime).To(Equal(thirdScrobble.SubmissionTime))

				Expect(scrobbles[1].ID).To(Equal(int64(1)))
				Expect(scrobbles[1].MediaFileID).To(Equal("1001"))
				Expect(scrobbles[1].SubmissionTime).To(Equal(firstScrobble.SubmissionTime))
			})

			It("returns scrobbles in a range", func() {
				scrobbles, err := repo.GetAll(ctx, model.QueryOptions{
					Filters: sqlb.GtOrEq{"submission_time": 1}})

				Expect(err).ToNot(HaveOccurred())
				Expect(scrobbles).To(HaveLen(1))

				Expect(scrobbles[0].ID).To(Equal(int64(3)))
				Expect(scrobbles[0].MediaFileID).To(Equal("1002"))
				Expect(scrobbles[0].SubmissionTime).To(Equal(thirdScrobble.SubmissionTime))
			})
		})
	})

	Context("non-admin user", func() {
		BeforeEach(func() {
			ctx = request.WithUser(log.NewContext(ctx), regularUser)
			repo = NewScrobbleRepository(GetDB())
		})

		Describe("Count", func() {
			It("Returns the number of scrobbles in the DB for admin user", func() {
				Expect(repo.CountAll(ctx)).To(Equal(int64(1)))
			})

			It("returns scrobbles in a range", func() {
				Expect(repo.CountAll(ctx, model.QueryOptions{Filters: sqlb.LtOrEq{"submission_time": 1}})).To(Equal(int64(0)))
			})
		})

		Describe("Get", func() {
			It("returns an existing scrobble for the user", func() {
				scrobble, err := repo.Get(ctx, "2")
				Expect(err).ToNot(HaveOccurred())
				Expect(scrobble.ID).To(Equal(int64(2)))
				Expect(scrobble.MediaFileID).To(Equal("1003"))
				Expect(scrobble.SubmissionTime).To(Equal(secondScrobble.SubmissionTime))
			})

			It("does not return a scrobble that exists for another user", func() {
				_, err := repo.Get(ctx, "1")
				Expect(err).To(MatchError(model.ErrNotFound))
			})

			It("does not return a scrobble that does not exist", func() {
				_, err := repo.Get(ctx, "444")
				Expect(err).To(MatchError(model.ErrNotFound))
			})
		})

		Describe("GetAll", func() {
			It("returns all scrobbles in reverse order", func() {
				scrobbles, err := repo.GetAll(ctx, model.QueryOptions{
					Sort:  "submission_time",
					Order: "DESC",
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(scrobbles).To(HaveLen(1))

				Expect(scrobbles[0].ID).To(Equal(int64(2)))
				Expect(scrobbles[0].MediaFileID).To(Equal("1003"))
				Expect(scrobbles[0].SubmissionTime).To(Equal(secondScrobble.SubmissionTime))
			})

			It("returns scrobbles in a range", func() {
				scrobbles, err := repo.GetAll(ctx, model.QueryOptions{
					Filters: sqlb.GtOrEq{"submission_time": 1}})

				Expect(err).ToNot(HaveOccurred())
				Expect(scrobbles).To(HaveLen(1))

				Expect(scrobbles[0].ID).To(Equal(int64(2)))
				Expect(scrobbles[0].MediaFileID).To(Equal("1003"))
				Expect(scrobbles[0].SubmissionTime).To(Equal(secondScrobble.SubmissionTime))
			})
		})
	})
})
