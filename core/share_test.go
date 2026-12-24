package core

import (
	"context"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Share", func() {
	var ds model.DataStore
	var share Share
	var ctx context.Context

	putTrack := func(id, title string) {
		GinkgoHelper()
		Expect(ds.MediaFile().Put(ctx, &model.MediaFile{ID: id, LibraryID: model.DefaultLibraryID, Path: id + ".mp3", Title: title})).To(Succeed())
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		ds = persistence.New(db.Db())
		for _, id := range []string{"user-1", "logged-in-user", "victim-user"} {
			Expect(ds.User().Put(ctx, &model.User{ID: id, UserName: id})).To(Succeed())
		}
		ctx = request.WithUser(ctx, model.User{ID: "user-1", UserName: "user-1"})
		share = NewShare(ds)
	})

	Describe("NewRepository", func() {
		var repo rest.Persistable[model.Share]

		BeforeEach(func() {
			repo = share.Repository().(rest.Persistable[model.Share])
			Expect(ds.Album().Put(ctx, &model.Album{ID: "123", Name: "Album", LibraryID: model.DefaultLibraryID})).To(Succeed())
		})

		Describe("Save", func() {
			It("it sets a random ID", func() {
				entity := &model.Share{Description: "test", ResourceIDs: "123"}
				id, err := repo.Save(ctx, entity)
				Expect(err).ToNot(HaveOccurred())
				Expect(id).ToNot(BeEmpty())
				Expect(entity.ID).To(Equal(id))
			})

			It("assigns the logged-in user as owner, ignoring a client-supplied UserID", func() {
				loggedInCtx := request.WithUser(ctx, model.User{ID: "logged-in-user"})
				repo := share.Repository().(rest.Persistable[model.Share])
				entity := &model.Share{Description: "test", ResourceIDs: "123", UserID: "victim-user"}
				_, err := repo.Save(loggedInCtx, entity)
				Expect(err).ToNot(HaveOccurred())
				Expect(entity.UserID).To(Equal("logged-in-user"))
				stored, err := ds.Share().Get(loggedInCtx, entity.ID)
				Expect(err).ToNot(HaveOccurred())
				Expect(stored.UserID).To(Equal("logged-in-user"))
			})

			DescribeTable("truncates the contents label to 30 runes",
				func(title, expected string) {
					putTrack("456", title)
					entity := &model.Share{Description: "test", ResourceIDs: "456"}
					_, err := repo.Save(ctx, entity)
					Expect(err).ToNot(HaveOccurred())
					Expect(entity.Contents).To(Equal(expected))
				},
				Entry("short ASCII", "Example Media File", "Example Media File"),
				Entry("long ASCII", "Example Media File But The Title Is Really Long For Testing Purposes", "Example Media File But The ..."),
				Entry("short CJK", "青春コンプレックス", "青春コンプレックス"),
				Entry("long CJK", "私の中の幻想的世界観及びその顕現を想起させたある現実での出来事に関する一考察", "私の中の幻想的世界観及びその顕現を想起させたある現実で..."),
			)

			It("fails when any of the resource IDs does not exist", func() {
				entity := &model.Share{Description: "test", ResourceIDs: "123,missing"}
				_, err := repo.Save(ctx, entity)
				Expect(err).To(MatchError(model.ErrNotFound))
			})

			It("fails when the resource IDs are of mixed types", func() {
				putTrack("456", "Example Media File")
				entity := &model.Share{Description: "test", ResourceIDs: "123,456"}
				_, err := repo.Save(ctx, entity)
				Expect(err).To(HaveOccurred())
			})

			It("creates a share with empty contents when all shared songs are missing", func() {
				Expect(ds.MediaFile().Put(ctx, &model.MediaFile{
					ID:        "missing-song",
					LibraryID: model.DefaultLibraryID,
					Path:      "gone.mp3",
					Title:     "Gone",
					Missing:   true,
				})).To(Succeed())
				entity := &model.Share{Description: "test", ResourceIDs: "missing-song"}
				id, err := repo.Save(ctx, entity)
				Expect(err).ToNot(HaveOccurred())
				Expect(id).ToNot(BeEmpty())
				Expect(entity.Contents).To(BeEmpty())
			})
		})

		Describe("Update", func() {
			It("filters out read-only fields", func() {
				id, err := repo.Save(ctx, &model.Share{Description: "old", ResourceIDs: "123"})
				Expect(err).ToNot(HaveOccurred())
				before, err := ds.Share().Get(ctx, id)
				Expect(err).ToNot(HaveOccurred())

				err = repo.Update(ctx, id, model.Share{Description: "new", Downloadable: true, Contents: "changed", ResourceIDs: "456", VisitCount: 99})
				Expect(err).ToNot(HaveOccurred())

				after, err := ds.Share().Get(ctx, id)
				Expect(err).ToNot(HaveOccurred())
				Expect(after.Description).To(Equal("new"))
				Expect(after.Downloadable).To(BeTrue())
				Expect(after.Contents).To(Equal(before.Contents))
				Expect(after.ResourceIDs).To(Equal("123"))
				Expect(after.VisitCount).To(BeZero())
			})

			DescribeTable("keeps the editable fields that were not sent",
				func(sent model.Share, col, description string, downloadable bool) {
					id, err := repo.Save(ctx, &model.Share{Description: "old", Downloadable: true, ResourceIDs: "123"})
					Expect(err).ToNot(HaveOccurred())

					Expect(repo.Update(ctx, id, sent, col)).To(Succeed())

					after, err := ds.Share().Get(ctx, id)
					Expect(err).ToNot(HaveOccurred())
					Expect(after.Description).To(Equal(description))
					Expect(after.Downloadable).To(Equal(downloadable))
					Expect(after.ResourceIDs).To(Equal("123"))
				},
				Entry("only description", model.Share{Description: "new"}, "description", "new", true),
				Entry("only downloadable", model.Share{Downloadable: false}, "downloadable", "old", false),
				Entry("only a read-only field", model.Share{ResourceIDs: "456"}, "resourceIds", "old", true),
			)
		})
	})
})
