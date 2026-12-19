package server

import (
	"context"
	"net/http"
	"net/http/httptest"

	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/core/pluginauth"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("loginFromHandoff", func() {
	var ctx context.Context
	var ds model.DataStore
	var logins *pluginauth.Service
	var jane model.User

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		ds = persistence.New(db.Db())
		auth.Init(ctx, ds)
		logins = pluginauth.New(ds, nil)
		jane = model.User{UserName: "jane", NewPassword: "pw"}
		Expect(ds.User().Put(ctx, &jane)).To(Succeed())
	})

	redeem := func(code string) (map[string]any, string) {
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/app/", nil)
		r.AddCookie(&http.Cookie{Name: loginHandoffCookie, Value: code})
		return loginFromHandoff(ds, logins, httptest.NewRecorder(), r)
	}

	It("returns a session for the user of the handoff", func() {
		session, errKey := redeem(logins.NewHandoff(jane.ID, nil))
		Expect(errKey).To(BeEmpty())
		Expect(session).To(HaveKeyWithValue("id", jane.ID))
	})

	It("keeps the session on the same account when another user takes over the username", func() {
		code := logins.NewHandoff(jane.ID, nil)
		renamed := jane
		renamed.UserName = "jane-old"
		Expect(ds.User().Put(ctx, &renamed)).To(Succeed())
		Expect(ds.User().Put(ctx, &model.User{UserName: "jane", NewPassword: "other", IsAdmin: true})).To(Succeed())

		session, errKey := redeem(code)
		Expect(errKey).To(BeEmpty())
		Expect(session).To(HaveKeyWithValue("id", jane.ID))
		Expect(session).To(HaveKeyWithValue("isAdmin", false))
	})

	It("refuses when the user is gone", func() {
		session, errKey := redeem(logins.NewHandoff("deleted", nil))
		Expect(session).To(BeNil())
		Expect(errKey).To(Equal(pluginauth.ErrorKeyFailed))
	})
})
