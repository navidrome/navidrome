package persistence

import (
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("ownedRepository", func() {
	var r ownedRepository

	Describe("ownedRow", func() {
		DescribeTable("matches the row, limited to what the logged-in user may write",
			func(user model.User, access writeAccess, expectedSQL string, expectedArgs ...any) {
				userCtx := request.WithUser(GinkgoT().Context(), user)
				sql, args, err := r.ownedRow(userCtx, "row-1", access).ToSQL()
				Expect(err).ToNot(HaveOccurred())
				Expect(sql).To(BeEquivalentTo(expectedSQL))
				Expect(args).To(Equal(expectedArgs))
			},
			Entry("admin, ownerOrAdmin: any row", model.User{ID: "admin", IsAdmin: true}, ownerOrAdmin,
				"(id = ?)", "row-1"),
			Entry("regular, ownerOrAdmin: own rows", model.User{ID: "user"}, ownerOrAdmin,
				"(id = ? AND user_id = ?)", "row-1", "user"),
			Entry("admin, ownerOnly: own rows", model.User{ID: "admin", IsAdmin: true}, ownerOnly,
				"(id = ? AND user_id = ?)", "row-1", "admin"),
			Entry("regular, ownerOnly: own rows", model.User{ID: "user"}, ownerOnly,
				"(id = ? AND user_id = ?)", "row-1", "user"),
		)
	})
})
