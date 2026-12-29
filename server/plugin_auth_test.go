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
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// afterGetUsers runs then after each Get, to change the users between two reads.
type afterGetUsers struct {
	model.UserRepository
	then func()
}

func (r afterGetUsers) Get(ctx context.Context, id string) (*model.User, error) {
	u, err := r.UserRepository.Get(ctx, id)
	r.then()
	return u, err
}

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

	redeem := func(ds model.DataStore) (map[string]any, string) {
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/app/", nil)
		r.AddCookie(&http.Cookie{Name: loginHandoffCookie, Value: logins.NewHandoff(jane.ID, nil)})
		return loginFromHandoff(ds, logins, httptest.NewRecorder(), r)
	}

	It("returns a session for the user of the handoff", func() {
		session, errKey := redeem(ds)
		Expect(errKey).To(BeEmpty())
		Expect(session).To(HaveKeyWithValue("id", jane.ID))
	})

	It("refuses when another user takes over the username meanwhile", func() {
		swapUsername := func() {
			renamed := jane
			renamed.UserName = "jane-old"
			Expect(ds.User().Put(ctx, &renamed)).To(Succeed())
			Expect(ds.User().Put(ctx, &model.User{UserName: "jane", NewPassword: "other", IsAdmin: true})).To(Succeed())
		}
		session, errKey := redeem(persistencetest.Stub(ds, persistencetest.Repos{
			User: func(r model.UserRepository) model.UserRepository { return afterGetUsers{r, swapUsername} },
		}))
		Expect(session).To(BeNil())
		Expect(errKey).To(Equal(pluginauth.ErrorKeyFailed))
	})
})
