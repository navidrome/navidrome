package apiauth

import (
	"context"
	"time"

	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Media tokens", func() {
	var ctx context.Context
	var svc *Service
	var now time.Time
	var u model.User

	issue := func(p *Principal, ttl time.Duration) *MediaToken {
		GinkgoHelper()
		mt, err := svc.IssueMediaToken(p, []string{ScopeArtwork}, ttl)
		Expect(err).ToNot(HaveOccurred())
		return mt
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		now = time.Now().UTC().Truncate(time.Second)
		svc = New(realDS)
		svc.SetClock(func() time.Time { return now })
		u = createUser(ctx, "pw", false)
	})

	It("authenticates as the grant's user with the token's scopes, never as a grant secret", func() {
		issued, p := login(ctx, svc, u, "pw", nil)
		mt := issue(p, 0)
		Expect(mt.ExpiresAt).To(BeNil())
		Expect(IsGrantSecret(mt.Token)).To(BeFalse())
		Expect(IsGrantSecret(issued.Secret)).To(BeTrue())

		mp, err := svc.AuthenticateMedia(ctx, mt.Token)
		Expect(err).ToNot(HaveOccurred())
		Expect(mp.User.ID).To(Equal(u.ID))
		Expect(mp.GrantID).To(Equal(issued.Grant.ID))
		Expect(mp.Scopes).To(Equal([]string{ScopeArtwork}))

		_, err = svc.Authenticate(ctx, mt.Token, "")
		Expect(err).To(MatchError(model.ErrInvalidAuth))
		_, err = svc.AuthenticateMedia(ctx, issued.Secret)
		Expect(err).To(MatchError(model.ErrInvalidAuth))
	})

	It("carries only the scopes its grant still holds", func() {
		_, p := login(ctx, svc, u, "pw", []string{ScopeRead})
		mp, err := svc.AuthenticateMedia(ctx, issue(p, 0).Token)
		Expect(err).ToNot(HaveOccurred())
		Expect(mp.Scopes).To(BeEmpty())
	})

	It("leaves the grant's last use untouched", func() {
		issued, err := svc.Login(ctx, u.UserName, "pw", meta, nil)
		Expect(err).ToNot(HaveOccurred())
		p := &Principal{User: u, GrantID: issued.Grant.ID}
		_, err = svc.AuthenticateMedia(ctx, issue(p, 0).Token)
		Expect(err).ToNot(HaveOccurred())
		g, err := realDS.Grant().Get(ctx, issued.Grant.ID)
		Expect(err).ToNot(HaveOccurred())
		Expect(g.LastUsedAt).To(BeNil())
	})

	DescribeTable("dies with its grant",
		func(kill func(p *Principal)) {
			_, p := login(ctx, svc, u, "pw", nil)
			mt := issue(p, 0)
			kill(p)
			_, err := svc.AuthenticateMedia(ctx, mt.Token)
			Expect(err).To(MatchError(model.ErrInvalidAuth))
		},
		Entry("revoked", func(p *Principal) { Expect(svc.RevokeGrant(ctx, p, p.GrantID)).To(Succeed()) }),
		Entry("idle", func(*Principal) { now = now.Add(IdleExpiry + time.Second) }),
		Entry("password changed elsewhere", func(*Principal) {
			u.NewPassword = "changed-elsewhere"
			Expect(realDS.User().Put(ctx, &u)).To(Succeed())
		}),
	)

	It("expires at expiresAt", func() {
		_, p := login(ctx, svc, u, "pw", nil)
		now = time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
		mt := issue(p, time.Hour)
		Expect(*mt.ExpiresAt).To(Equal(now.Add(time.Hour)))
		_, err := svc.AuthenticateMedia(ctx, mt.Token)
		Expect(err).To(MatchError(model.ErrInvalidAuth))
	})

	It("rejects a token naming another user than its grant's owner", func() {
		_, p := login(ctx, svc, u, "pw", nil)
		other := createUser(ctx, "pw", false)
		_, forged, err := auth.MediaTokenAuth.Encode(map[string]any{"sub": other.ID, claimGrant: p.GrantID, claimScopes: ScopeArtwork})
		Expect(err).ToNot(HaveOccurred())
		_, err = svc.AuthenticateMedia(ctx, forged)
		Expect(err).To(MatchError(model.ErrInvalidAuth))
	})

	It("rejects a token signed with another key", func() {
		_, p := login(ctx, svc, u, "pw", nil)
		_, foreign, err := auth.PublicTokenAuth.Encode(map[string]any{"sub": u.ID, claimGrant: p.GrantID, claimScopes: ScopeArtwork})
		Expect(err).ToNot(HaveOccurred())
		_, err = svc.AuthenticateMedia(ctx, foreign)
		Expect(err).To(MatchError(model.ErrInvalidAuth))
	})
})
