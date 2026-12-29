package persistence

import (
	"context"
	"database/sql"
	"time"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("RadioRepository", func() {
	var repo model.RadioRepository
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	Describe("Admin User", func() {
		BeforeEach(func() {
			ctx = request.WithUser(log.NewContext(ctx), model.User{ID: "userid", UserName: "userid", IsAdmin: true})
			repo = newSQLStore(testDB()).Radio()
			_ = repo.Put(ctx, &radioWithHomePage)
		})

		AfterEach(func() {
			all, _ := repo.GetAll(ctx)

			for _, radio := range all {
				_ = repo.Delete(ctx, radio.ID)
			}

			for i := range testRadios {
				Expect(repo.Put(ctx, new(testRadios[i]))).To(Succeed())
			}
		})

		Describe("Put", func() {
			It("keeps CreatedAt when updating an existing radio", func() {
				radio := model.Radio{Name: "Created At", StreamUrl: "https://example.com/created.mp3"}
				Expect(repo.Put(ctx, &radio)).To(Succeed())
				created, err := repo.Get(ctx, radio.ID)
				Expect(err).ToNot(HaveOccurred())

				radio.CreatedAt = time.Date(2019, 6, 1, 12, 0, 0, 0, time.UTC)
				radio.Name = "Created At (renamed)"
				Expect(repo.Put(ctx, &radio)).To(Succeed())

				saved, err := repo.Get(ctx, radio.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(saved.Name).To(Equal("Created At (renamed)"))
				Expect(saved.CreatedAt).To(BeTemporally("==", created.CreatedAt))
			})
		})

		Describe("Delete", func() {
			It("deletes existing item", func() {
				err := repo.Delete(ctx, radioWithHomePage.ID)

				Expect(err).ToNot(HaveOccurred())

				_, err = repo.Get(ctx, radioWithHomePage.ID)
				Expect(err).To(MatchError(model.ErrNotFound))
			})

			It("errors when missing", func() {
				Expect(repo.Delete(ctx, "notanid")).To(MatchError(model.ErrNotFound))
			})
		})

		Describe("Put", func() {
			It("successfully updates item", func() {
				err := repo.Put(ctx, &model.Radio{
					ID:        radioWithHomePage.ID,
					Name:      "New Name",
					StreamUrl: "https://example.com:4533/app",
				})

				Expect(err).ToNot(HaveOccurred())

				item, err := repo.Get(ctx, radioWithHomePage.ID)
				Expect(err).ToNot(HaveOccurred())

				Expect(item.HomePageUrl).To(Equal(""))
			})

			It("enqueues artwork resolution for the saved radio", func() {
				err := repo.Put(ctx, &model.Radio{
					Name:      "Artwork radio",
					StreamUrl: "https://example.com:4533/artwork",
				})
				Expect(err).ToNot(HaveOccurred())

				all, err := repo.GetAll(ctx)
				Expect(err).ToNot(HaveOccurred())
				created := all[len(all)-1]

				queueRepo := newSQLStore(testDB()).ArtworkQueue()
				queued, err := queueRepo.DequeueBatch(ctx, 1000)
				Expect(err).ToNot(HaveOccurred())
				Expect(queued).To(ContainElement(SatisfyAll(
					HaveField("ItemKind", "ra"),
					HaveField("ItemID", created.ID),
					HaveField("Priority", model.ArtworkPriorityBump),
				)))
			})
		})

		Describe("Update", func() {
			It("only writes the columns sent by the client", func() {
				radio := radioWithHomePage
				radio.UploadedImage = "cover.png"
				Expect(repo.Put(ctx, &radio)).To(Succeed())

				Expect(repo.Update(ctx, radio.ID, model.Radio{Name: "Renamed"}, "name")).To(Succeed())

				item, err := repo.Get(ctx, radio.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(item.Name).To(Equal("Renamed"))
				Expect(item.UploadedImage).To(Equal("cover.png"))
				Expect(item.StreamUrl).To(Equal(radio.StreamUrl))
				Expect(item.HomePageUrl).To(Equal(radio.HomePageUrl))
			})

			It("writes every editable field", func() {
				radio := radioWithHomePage
				Expect(repo.Put(ctx, &radio)).To(Succeed())
				sent := model.Radio{Name: "New", StreamUrl: "https://example.com/new", HomePageUrl: "https://example.com/new-home"}

				Expect(repo.Update(ctx, radio.ID, sent, "name", "streamUrl", "homePageUrl")).To(Succeed())

				item, err := repo.Get(ctx, radio.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(item.Name).To(Equal("New"))
				Expect(item.StreamUrl).To(Equal("https://example.com/new"))
				Expect(item.HomePageUrl).To(Equal("https://example.com/new-home"))
			})

			It("does not blank a field sent with its column name", func() {
				radio := radioWithHomePage
				Expect(repo.Put(ctx, &radio)).To(Succeed())

				Expect(repo.Update(ctx, radio.ID, model.Radio{Name: "Renamed"}, "name", "stream_url")).To(Succeed())

				item, err := repo.Get(ctx, radio.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(item.Name).To(Equal("Renamed"))
				Expect(item.StreamUrl).To(Equal(radio.StreamUrl))
			})

			Context("when the client sends an uploaded image", func() {
				var radio model.Radio
				planted := model.Radio{Name: "Renamed", StreamUrl: "https://example.com/new", UploadedImage: "../../navidrome.db"}

				BeforeEach(func() {
					radio = radioWithHomePage
					radio.UploadedImage = "cover.png"
					Expect(repo.Put(ctx, &radio)).To(Succeed())
				})

				It("ignores it when listed with other columns", func() {
					Expect(repo.Update(ctx, radio.ID, planted, "name", "uploadedImage")).To(Succeed())

					item, err := repo.Get(ctx, radio.ID)
					Expect(err).ToNot(HaveOccurred())
					Expect(item.Name).To(Equal("Renamed"))
					Expect(item.UploadedImage).To(Equal("cover.png"))
				})

				It("changes nothing when it is the only column", func() {
					Expect(repo.Update(ctx, radio.ID, planted, "uploadedImage")).To(Succeed())

					item, err := repo.Get(ctx, radio.ID)
					Expect(err).ToNot(HaveOccurred())
					Expect(item.Name).To(Equal(radio.Name))
					Expect(item.UploadedImage).To(Equal("cover.png"))
				})

				It("changes nothing when no columns are listed", func() {
					Expect(repo.Update(ctx, radio.ID, planted)).To(Succeed())

					item, err := repo.Get(ctx, radio.ID)
					Expect(err).ToNot(HaveOccurred())
					Expect(item.Name).To(Equal(radio.Name))
					Expect(item.StreamUrl).To(Equal(radio.StreamUrl))
					Expect(item.UploadedImage).To(Equal("cover.png"))
				})
			})

			It("does not create a radio for an unknown id", func() {
				err := repo.Update(ctx, "new-radio-id", model.Radio{Name: "Created", StreamUrl: "https://example.com/new"}, "name", "streamUrl")
				Expect(err).To(MatchError(model.ErrNotFound))

				_, err = repo.Get(ctx, "new-radio-id")
				Expect(err).To(MatchError(model.ErrNotFound))
			})
		})

		Describe("Save", func() {
			It("creates a new radio without the client's id or uploaded image", func() {
				id, err := repo.Save(ctx, &model.Radio{
					ID:            radioWithHomePage.ID,
					Name:          "Created",
					StreamUrl:     "https://example.com/created",
					UploadedImage: "../../navidrome.db",
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(id).ToNot(Equal(radioWithHomePage.ID))

				item, err := repo.Get(ctx, id)
				Expect(err).ToNot(HaveOccurred())
				Expect(item.Name).To(Equal("Created"))
				Expect(item.UploadedImage).To(BeEmpty())

				existing, err := repo.Get(ctx, radioWithHomePage.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(existing.Name).To(Equal(radioWithHomePage.Name))
			})
		})
	})

	Describe("Annotations", func() {
		var id string
		var tx *sql.Tx

		BeforeEach(func() {
			ctx = request.WithUser(log.NewContext(ctx), model.User{ID: "userid", UserName: "userid"})
			var err error
			tx, err = testDB().BeginTx(ctx, nil)
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(func() { _ = tx.Rollback() })
			repo = newSQLStore(tx).Radio()
			id = radioWithHomePage.ID
		})

		It("returns the user's star, rating and plays from Get and GetAll", func() {
			playedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			Expect(repo.SetStar(ctx, true, id)).To(Succeed())
			Expect(repo.SetRating(ctx, 4, id)).To(Succeed())
			Expect(repo.IncPlayCount(ctx, id, playedAt)).To(Succeed())
			Expect(repo.IncPlayCount(ctx, id, playedAt)).To(Succeed())

			annotated := SatisfyAll(
				HaveField("ID", id),
				HaveField("Starred", BeTrue()),
				HaveField("Rating", 4),
				HaveField("AverageRating", 4.0),
				HaveField("PlayCount", int64(2)),
				HaveField("PlayDate", HaveValue(BeTemporally("==", playedAt))),
			)
			Expect(repo.Get(ctx, id)).To(HaveValue(annotated))
			all, err := repo.GetAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(all).To(HaveLen(len(testRadios)))
			Expect(all).To(ContainElement(annotated))
		})

		It("keeps the star and rating of each user apart, but shares the average", func() {
			otherCtx := request.WithUser(ctx, model.User{ID: "2222", UserName: "regular-user"})
			Expect(repo.SetStar(ctx, true, id)).To(Succeed())
			Expect(repo.SetRating(ctx, 5, id)).To(Succeed())
			Expect(repo.SetRating(otherCtx, 2, id)).To(Succeed())

			other, err := repo.Get(otherCtx, id)
			Expect(err).ToNot(HaveOccurred())
			Expect(other.Starred).To(BeFalse())
			Expect(other.Rating).To(Equal(2))
			Expect(other.AverageRating).To(Equal(3.5))
		})

		DescribeTable("filters and counts by the starred REST filter",
			func(starred, expectedID string) {
				Expect(repo.SetStar(ctx, true, id)).To(Succeed())
				options := rest.QueryOptions{Filters: map[string]any{"starred": starred}}

				res, err := repo.ReadAll(ctx, options)
				Expect(err).ToNot(HaveOccurred())
				Expect(res).To(HaveExactElements(HaveField("ID", expectedID)))
				Expect(repo.Count(ctx, options)).To(Equal(int64(1)))
			},
			Entry("starred", "true", radioWithHomePage.ID),
			Entry("not starred", "false", radioWithoutHomePage.ID),
		)

		It("sorts by play count", func() {
			Expect(repo.IncPlayCount(ctx, id, time.Now())).To(Succeed())

			res, err := repo.ReadAll(ctx, rest.QueryOptions{Sort: "playCount", Order: "desc"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res[0].ID).To(Equal(id))
			res, err = repo.ReadAll(ctx, rest.QueryOptions{Sort: "playCount", Order: "asc"})
			Expect(err).ToNot(HaveOccurred())
			Expect(res[len(res)-1].ID).To(Equal(id))
		})

		It("removes the annotations of deleted radios in the garbage collection", func() {
			adminCtx := request.WithUser(ctx, model.User{ID: "userid", UserName: "userid", IsAdmin: true})
			radio := model.Radio{Name: "Short lived", StreamUrl: "https://example.com/short"}
			Expect(repo.Put(adminCtx, &radio)).To(Succeed())
			Expect(repo.SetStar(ctx, true, radio.ID, id)).To(Succeed())
			Expect(repo.Delete(adminCtx, radio.ID)).To(Succeed())

			Expect(repo.(*radioRepository).cleanAnnotations(ctx)).To(Succeed())

			left, err := sqlb.Select("item_id").From("annotation").Where(sqlb.Eq{"item_type": "radio"}).Column[string](ctx, tx)
			Expect(err).ToNot(HaveOccurred())
			Expect(left).To(ConsistOf(id))
		})
	})

	Describe("Regular User", func() {
		BeforeEach(func() {
			ctx = request.WithUser(log.NewContext(ctx), model.User{ID: "userid", UserName: "userid", IsAdmin: false})
			repo = newSQLStore(testDB()).Radio()
		})

		Describe("Count", func() {
			It("returns the number of radios in the DB", func() {
				Expect(repo.CountAll(ctx)).To(Equal(int64(2)))
			})
		})

		Describe("Delete", func() {
			It("fails to delete items", func() {
				err := repo.Delete(ctx, radioWithHomePage.ID)

				Expect(err).To(Equal(rest.ErrPermissionDenied))
			})
		})

		Describe("Get", func() {
			It("returns an existing item", func() {
				res, err := repo.Get(ctx, radioWithHomePage.ID)

				Expect(err).ToNot(HaveOccurred())
				Expect(res.ID).To(Equal(radioWithHomePage.ID))
			})

			It("errors when missing", func() {
				_, err := repo.Get(ctx, "notanid")

				Expect(err).To(MatchError(model.ErrNotFound))
			})
		})

		Describe("GetAll", func() {
			It("returns all items from the DB", func() {
				all, err := repo.GetAll(ctx)
				Expect(err).ToNot(HaveOccurred())
				Expect(all[0].ID).To(Equal(radioWithoutHomePage.ID))
				Expect(all[1].ID).To(Equal(radioWithHomePage.ID))
			})
		})

		Describe("Put", func() {
			It("fails to update item", func() {
				err := repo.Put(ctx, &model.Radio{
					ID:        radioWithHomePage.ID,
					Name:      "New Name",
					StreamUrl: "https://example.com:4533/app",
				})

				Expect(err).To(Equal(rest.ErrPermissionDenied))
			})
		})
	})
})
