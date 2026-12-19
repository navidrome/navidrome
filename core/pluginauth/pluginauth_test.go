package pluginauth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Service", func() {
	var ctx context.Context
	var ds model.DataStore
	var oidc *fakeProvider
	var svc *Service

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		ds = persistence.New(db.Db())
		oidc = &fakeProvider{
			logins:    []Login{{ID: "google", Label: "Sign in with Google"}},
			startResp: StartResponse{RedirectURL: "https://idp.example.com/auth?x=1", Keep: "pkce"},
			identity:  auth.ExternalIdentity{Subject: "iss|1", Username: "jane"},
			policy:    auth.AccountPolicy{AllowsUser: func(string) bool { return true }, CreateUsers: true},
		}
		svc = New(ds, fakeLoader{"oidc": oidc})
		Expect(ds.User().Put(ctx, &model.User{UserName: "admin", IsAdmin: true, NewPassword: "pw"})).To(Succeed())
	})

	begin := func() (recordID, state string) {
		GinkgoHelper()
		recordID, redirect, err := svc.Begin(ctx, "oidc", "google", "https://nd.example.com/cb")
		Expect(err).ToNot(HaveOccurred())
		Expect(redirect).To(Equal("https://idp.example.com/auth?x=1"))
		return recordID, oidc.starts[len(oidc.starts)-1].State
	}

	finish := func(recordID string, query map[string]string) (*model.User, error) {
		return svc.Finish(ctx, recordID, "oidc", "google", query)
	}

	Describe("Buttons", func() {
		It("lists the valid logins of every plugin that answers, by plugin name", func() {
			loader := fakeLoader{
				"zeta":   {logins: []Login{{ID: "z", Label: "Z"}}},
				"alpha":  {logins: []Login{{ID: "a1", Label: "A1"}, {ID: "Bad ID", Label: "Bad"}, {ID: "a2", Label: "A2"}}},
				"broken": {loginsErr: errors.New("boom")},
			}
			buttons := New(ds, loader).Buttons(ctx)
			Expect(buttons).To(Equal([]Button{
				{Plugin: "alpha", Login: "a1", Label: "A1"},
				{Plugin: "alpha", Login: "a2", Label: "A2"},
				{Plugin: "zeta", Login: "z", Label: "Z"},
			}))
		})
	})

	Describe("Begin", func() {
		It("sends the callback URL and a random state to the plugin, and returns its redirect URL", func() {
			_, first := begin()
			_, second := begin()

			Expect(oidc.starts).To(HaveLen(2))
			Expect(oidc.starts[0].LoginID).To(Equal("google"))
			Expect(oidc.starts[0].CallbackURL).To(Equal("https://nd.example.com/cb"))
			Expect(len(first)).To(BeNumerically(">=", 22))
			Expect(first).ToNot(Equal(second))
		})

		It("rejects an unknown plugin or login without calling the plugin", func() {
			_, _, err := svc.Begin(ctx, "nope", "google", "cb")
			Expect(err).To(MatchError(ErrUnknownLogin))
			_, _, err = svc.Begin(ctx, "oidc", "github", "cb")
			Expect(err).To(MatchError(ErrUnknownLogin))
			Expect(oidc.starts).To(BeEmpty())
		})

		DescribeTable("rejects a redirect URL that is not http or https",
			func(redirect string) {
				oidc.startResp.RedirectURL = redirect
				_, _, err := svc.Begin(ctx, "oidc", "google", "cb")
				Expect(err).To(MatchError(ContainSubstring("invalid redirect URL")))
			},
			Entry("javascript", "javascript:alert(1)"),
			Entry("data", "data:text/html,hi"),
			Entry("relative", "/app/"),
			Entry("no host", "https:///path"),
			Entry("empty", ""),
		)

		It("fails when the plugin fails", func() {
			oidc.startErr = errors.New("idp down")
			_, _, err := svc.Begin(ctx, "oidc", "google", "cb")
			Expect(err).To(MatchError(ContainSubstring("idp down")))
		})
	})

	Describe("Finish", func() {
		It("gives the plugin the query, the kept value and the callback URL, and returns the user", func() {
			recordID, state := begin()
			user, err := finish(recordID, map[string]string{"state": state, "code": "abc"})
			Expect(err).ToNot(HaveOccurred())
			Expect(user.UserName).To(Equal("jane"))

			Expect(oidc.callbacks).To(ConsistOf(CallbackRequest{
				LoginID: "google", CallbackURL: "https://nd.example.com/cb",
				Query: map[string]string{"state": state, "code": "abc"}, Keep: "pkce",
			}))
		})

		It("rejects an unknown record", func() {
			_, state := begin()
			_, err := finish("not-a-record", map[string]string{"state": state})
			Expect(err).To(MatchError(ErrInvalidLogin))
			Expect(oidc.callbacks).To(BeEmpty())
		})

		It("rejects a replayed callback", func() {
			recordID, state := begin()
			_, err := finish(recordID, map[string]string{"state": state})
			Expect(err).ToNot(HaveOccurred())

			_, err = finish(recordID, map[string]string{"state": state})
			Expect(err).To(MatchError(ErrInvalidLogin))
			Expect(oidc.callbacks).To(HaveLen(1))
		})

		It("rejects a wrong state, and the record cannot be retried", func() {
			recordID, state := begin()
			_, err := finish(recordID, map[string]string{"state": state + "x"})
			Expect(err).To(MatchError(ErrInvalidLogin))

			_, err = finish(recordID, map[string]string{"state": state})
			Expect(err).To(MatchError(ErrInvalidLogin))
			Expect(oidc.callbacks).To(BeEmpty())
		})

		It("rejects a missing state", func() {
			recordID, _ := begin()
			_, err := finish(recordID, map[string]string{})
			Expect(err).To(MatchError(ErrInvalidLogin))
		})

		It("rejects a record started for another plugin", func() {
			other := &fakeProvider{logins: oidc.logins, identity: oidc.identity, policy: oidc.policy}
			svc = New(ds, fakeLoader{"oidc": oidc, "other": other})
			recordID, state := begin()
			_, err := svc.Finish(ctx, recordID, "other", "google", map[string]string{"state": state})
			Expect(err).To(MatchError(ErrInvalidLogin))
			Expect(other.callbacks).To(BeEmpty())
		})

		It("rejects a record started for another login", func() {
			oidc.logins = append(oidc.logins, Login{ID: "github", Label: "GitHub"})
			recordID, state := begin()
			_, err := svc.Finish(ctx, recordID, "oidc", "github", map[string]string{"state": state})
			Expect(err).To(MatchError(ErrInvalidLogin))
			Expect(oidc.callbacks).To(BeEmpty())
		})

		It("fails when the plugin fails", func() {
			oidc.callbackErr = errors.New("token rejected")
			recordID, state := begin()
			_, err := finish(recordID, map[string]string{"state": state})
			Expect(err).To(MatchError(ContainSubstring("token rejected")))
		})

		It("accepts the longest OpenID Connect sub with its issuer in front", func() {
			oidc.identity.Subject = "https://sso.example.com/realms/home|" + strings.Repeat("s", 255)
			recordID, state := begin()
			user, err := finish(recordID, map[string]string{"state": state})
			Expect(err).ToNot(HaveOccurred())
			link, err := ds.UserIdentity().Get(ctx, "oidc", "google", oidc.identity.Subject)
			Expect(err).ToNot(HaveOccurred())
			Expect(link.UserID).To(Equal(user.ID))
		})

		DescribeTable("rejects an identity without a usable subject or username",
			func(identity auth.ExternalIdentity) {
				oidc.identity = identity
				recordID, state := begin()
				_, err := finish(recordID, map[string]string{"state": state})
				Expect(err).To(MatchError(ContainSubstring("invalid subject or username")))
				_, err = ds.User().FindByUsername(ctx, "jane")
				Expect(err).To(MatchError(model.ErrNotFound))
			},
			Entry("empty subject", auth.ExternalIdentity{Username: "jane"}),
			Entry("subject over 1024 bytes", auth.ExternalIdentity{Subject: strings.Repeat("s", 1025), Username: "jane"}),
			Entry("empty username", auth.ExternalIdentity{Subject: "iss|1"}),
		)
	})

	Describe("handoffs", func() {
		It("returns a user handoff once", func() {
			code := svc.NewHandoff("user-1", nil)
			h, ok := svc.TakeHandoff(code)
			Expect(ok).To(BeTrue())
			Expect(h).To(Equal(Handoff{UserID: "user-1"}))

			_, ok = svc.TakeHandoff(code)
			Expect(ok).To(BeFalse())
		})

		It("keeps only an error key, never the error text", func() {
			h, _ := svc.TakeHandoff(svc.NewHandoff("", auth.ErrNotAllowed))
			Expect(h).To(Equal(Handoff{Error: ErrorKeyNotAllowed}))
			h, _ = svc.TakeHandoff(svc.NewHandoff("", errors.New("secret plugin text")))
			Expect(h).To(Equal(Handoff{Error: ErrorKeyFailed}))
		})

		It("does not return a handoff for an unknown code", func() {
			_, ok := svc.TakeHandoff("nope")
			Expect(ok).To(BeFalse())
		})
	})
})

func TestLoginRecordExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &fakeProvider{
			logins:    []Login{{ID: "google"}},
			startResp: StartResponse{RedirectURL: "https://idp.example.com"},
		}
		svc := New(nil, fakeLoader{"oidc": p})
		defer stopJanitors(svc)
		recordID, _, err := svc.Begin(t.Context(), "oidc", "google", "cb")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(LoginTTL + time.Second)

		_, err = svc.Finish(t.Context(), recordID, "oidc", "google", map[string]string{"state": p.starts[0].State})
		if !errors.Is(err, ErrInvalidLogin) {
			t.Fatalf("want ErrInvalidLogin after the record expired, got %v", err)
		}
		if len(p.callbacks) != 0 {
			t.Fatal("expired record reached the plugin")
		}
	})
}

func TestHandoffExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := New(nil, nil)
		defer stopJanitors(svc)
		fresh := svc.NewHandoff("user-1", nil)
		stale := svc.NewHandoff("user-1", nil)
		time.Sleep(HandoffTTL - time.Second)
		if _, ok := svc.TakeHandoff(fresh); !ok {
			t.Fatal("handoff expired before its TTL")
		}
		time.Sleep(2 * time.Second)
		if _, ok := svc.TakeHandoff(stale); ok {
			t.Fatal("handoff still valid after its TTL")
		}
	})
}

// stopJanitors ends the cache cleanup goroutines, which a synctest bubble requires before it returns.
func stopJanitors(svc *Service) {
	svc.records.Stop()
	svc.handoffs.Stop()
}
