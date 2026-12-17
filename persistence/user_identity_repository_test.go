package persistence

import (
	"context"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("UserIdentityRepository", func() {
	var ctx context.Context
	var repo model.UserIdentityRepository

	BeforeEach(func() {
		ctx = log.NewContext(GinkgoT().Context())
		repo = newSQLStore(testDB()).UserIdentity()
		DeferCleanup(func() {
			_, _ = sqlb.Expr("delete from user_identity").Exec(ctx, testDB())
		})
	})

	It("stores a link and finds it by plugin, login and subject", func() {
		Expect(repo.Put(ctx, &model.UserIdentity{PluginID: "oidc", LoginID: "google", Subject: "iss|1", UserID: regularUser.ID})).To(Succeed())

		ui, err := repo.Get(ctx, "oidc", "google", "iss|1")
		Expect(err).ToNot(HaveOccurred())
		Expect(ui.UserID).To(Equal(regularUser.ID))
		Expect(ui.CreatedAt).To(BeTemporally("~", time.Now(), 5*time.Second))
		Expect(ui.LastLoginAt).To(BeNil())

		_, err = repo.Get(ctx, "oidc", "other", "iss|1")
		Expect(err).To(MatchError(model.ErrNotFound))
	})

	It("refuses a second link for the same subject", func() {
		Expect(repo.Put(ctx, &model.UserIdentity{PluginID: "oidc", LoginID: "google", Subject: "iss|1", UserID: regularUser.ID})).To(Succeed())
		Expect(repo.Put(ctx, &model.UserIdentity{PluginID: "oidc", LoginID: "google", Subject: "iss|1", UserID: adminUser.ID})).ToNot(Succeed())

		ui, err := repo.Get(ctx, "oidc", "google", "iss|1")
		Expect(err).ToNot(HaveOccurred())
		Expect(ui.UserID).To(Equal(regularUser.ID))
	})

	It("records the last login of one link only", func() {
		Expect(repo.Put(ctx, &model.UserIdentity{PluginID: "oidc", LoginID: "google", Subject: "iss|1", UserID: regularUser.ID})).To(Succeed())
		Expect(repo.Put(ctx, &model.UserIdentity{PluginID: "oidc", LoginID: "google", Subject: "iss|2", UserID: adminUser.ID})).To(Succeed())

		Expect(repo.TouchLogin(ctx, "oidc", "google", "iss|1")).To(Succeed())

		touched, err := repo.Get(ctx, "oidc", "google", "iss|1")
		Expect(err).ToNot(HaveOccurred())
		Expect(touched.LastLoginAt).ToNot(BeNil())
		Expect(*touched.LastLoginAt).To(BeTemporally("~", time.Now(), 5*time.Second))
		other, err := repo.Get(ctx, "oidc", "google", "iss|2")
		Expect(err).ToNot(HaveOccurred())
		Expect(other.LastLoginAt).To(BeNil())
	})

	It("deletes the links of a deleted user", func() {
		users := newSQLStore(testDB()).User()
		u := &model.User{UserName: "linked-user", NewPassword: "pw"}
		Expect(users.Put(ctx, u)).To(Succeed())
		Expect(repo.Put(ctx, &model.UserIdentity{PluginID: "oidc", LoginID: "google", Subject: "iss|9", UserID: u.ID})).To(Succeed())

		Expect(users.Delete(request.WithUser(ctx, adminUser), u.ID)).To(Succeed())

		_, err := repo.Get(ctx, "oidc", "google", "iss|9")
		Expect(err).To(MatchError(model.ErrNotFound))
	})
})
