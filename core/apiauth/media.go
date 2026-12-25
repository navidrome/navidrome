package apiauth

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/jwtauth/v5"
	"github.com/lestrrat-go/jwx/v3/jwt"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/model"
)

// MediaScopes are the scopes a media token can carry: those of the modules whose operations accept one.
var MediaScopes = []string{ScopeArtwork}

const (
	claimGrant  = "gid"
	claimScopes = "scp"
)

type MediaToken struct {
	Token     string
	Scopes    []string
	ExpiresAt *time.Time
}

// IsGrantSecret tells a grant secret from a media token, which is a JWT.
func IsGrantSecret(credential string) bool {
	return strings.HasPrefix(credential, secretPrefix)
}

// IssueMediaToken signs a token for p's grant carrying scopes, which the caller checked p holds. A zero ttl never expires.
func (s *Service) IssueMediaToken(p *Principal, scopes []string, ttl time.Duration) (*MediaToken, error) {
	now := s.now()
	scopes = normalize(scopes)
	claims := map[string]any{
		jwt.IssuerKey: consts.JWTIssuer, jwt.IssuedAtKey: now.Unix(), jwt.SubjectKey: p.User.ID,
		claimGrant: p.GrantID, claimScopes: strings.Join(scopes, " "),
	}
	mt := &MediaToken{Scopes: scopes}
	if ttl > 0 {
		exp := now.Add(ttl).Truncate(time.Second).UTC()
		claims[jwt.ExpirationKey] = exp.Unix()
		mt.ExpiresAt = &exp
	}
	_, token, err := auth.MediaTokenAuth.Encode(claims)
	if err != nil {
		return nil, err
	}
	mt.Token = token
	return mt, nil
}

// AuthenticateMedia resolves a media token through its grant, which must still pass every check a grant secret
// does. The token carries only the scopes the grant still holds, and leaves the grant's last use untouched.
func (s *Service) AuthenticateMedia(ctx context.Context, token string) (*Principal, error) {
	t, err := jwtauth.VerifyToken(auth.MediaTokenAuth, token)
	if err != nil {
		return nil, model.ErrInvalidAuth
	}
	userID, _ := t.Subject()
	var grantID, scopes string
	if t.Get(claimGrant, &grantID) != nil || t.Get(claimScopes, &scopes) != nil || userID == "" {
		return nil, model.ErrInvalidAuth
	}
	g, err := s.ds.Grant().Get(ctx, grantID)
	if errors.Is(err, model.ErrNotFound) {
		return nil, model.ErrInvalidAuth
	}
	if err != nil {
		return nil, err
	}
	if g.UserID != userID {
		return nil, model.ErrInvalidAuth
	}
	p, _, err := s.principal(ctx, g)
	if err != nil {
		return nil, err
	}
	carried := strings.Fields(scopes)
	p.Scopes = slices.DeleteFunc(p.Scopes, func(s string) bool { return !slices.Contains(carried, s) })
	return p, nil
}
