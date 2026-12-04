package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-chi/chi/v5"
	"github.com/lestrrat-go/jwx/v3/jwt"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/core/publicurl"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
	"golang.org/x/oauth2"
)

const (
	// oidcFlowCookie and its sibling use __Host- so other subdomains cannot plant them
	oidcFlowCookie    = "__Host-nd-oidc-flow"
	oidcSessionCookie = "__Host-nd-oidc-session"
	oidcFlowAudience  = "oidc-flow"
	oidcFlowTTL       = 10 * time.Minute
	oidcSessionTTL    = time.Minute
	oidcCallbackPath  = "/auth/oidc/callback"
)

type oidcFlow struct {
	state, nonce, verifier string
}

// oidcError carries a message that is safe to show to the person logging in.
type oidcError struct {
	status  int
	message string
	cause   error
}

func (e *oidcError) Error() string { return fmt.Sprintf("%s: %v", e.message, e.cause) }

type oidcHandler struct {
	ds       model.DataStore
	mu       sync.Mutex
	provider *oidc.Provider
}

func mountOIDCRoutes(r chi.Router, ds model.DataStore) {
	if !conf.Server().OIDC.Enabled {
		return
	}
	h := &oidcHandler{ds: ds}
	r.Get("/oidc/login", h.login)
	limited := r.With()
	if conf.Server().AuthRequestLimit > 0 {
		limited = r.With(ClientIPRateLimiter(conf.Server().AuthRequestLimit, conf.Server().AuthWindowLength))
	}
	limited.Get("/oidc/callback", h.callback)
}

func oidcContext(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, &http.Client{Timeout: 10 * time.Second})
}

// getProvider runs discovery on first use, so an unreachable provider never blocks server startup.
func (h *oidcHandler) getProvider(ctx context.Context) (*oidc.Provider, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.provider != nil {
		return h.provider, nil
	}
	// The provider keeps this context for later key fetches, so it must outlive the request
	p, err := oidc.NewProvider(oidcContext(context.WithoutCancel(ctx)), conf.Server().OIDC.IssuerURL)
	if err != nil {
		return nil, &oidcError{http.StatusBadGateway, "Could not reach the identity provider", err}
	}
	h.provider = p
	return p, nil
}

func oauthConfig(ctx context.Context, p *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     conf.Server().OIDC.ClientID,
		ClientSecret: conf.Server().OIDC.ClientSecret,
		Endpoint:     p.Endpoint(),
		RedirectURL:  publicurl.AbsoluteURL(ctx, oidcCallbackPath, nil),
		Scopes:       strings.Fields(conf.Server().OIDC.Scopes),
	}
}

func (h *oidcHandler) login(w http.ResponseWriter, r *http.Request) {
	p, err := h.getProvider(r.Context())
	if err != nil {
		oidcFail(w, r, err)
		return
	}
	flow := oidcFlow{state: rand.Text(), nonce: rand.Text(), verifier: oauth2.GenerateVerifier()}
	cookie, err := auth.EncodeToken(map[string]any{
		jwt.AudienceKey:   []string{oidcFlowAudience},
		jwt.ExpirationKey: time.Now().Add(oidcFlowTTL).Unix(),
		"state":           flow.state,
		"nonce":           flow.nonce,
		"verifier":        flow.verifier,
	})
	if err != nil {
		oidcFail(w, r, err)
		return
	}
	setOIDCCookie(w, oidcFlowCookie, cookie, oidcFlowTTL)
	w.Header().Set("Cache-Control", "no-store")
	url := oauthConfig(r.Context(), p).AuthCodeURL(flow.state, oidc.Nonce(flow.nonce), oauth2.S256ChallengeOption(flow.verifier))
	http.Redirect(w, r, url, http.StatusFound)
}

func (h *oidcHandler) callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	// A flow is good for one attempt, whatever its outcome
	setOIDCCookie(w, oidcFlowCookie, "", 0)

	flow, err := readOIDCFlow(r)
	if err != nil {
		oidcFail(w, r, &oidcError{http.StatusBadRequest, "This login attempt has expired or was not started here", err})
		return
	}
	query := r.URL.Query()
	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(flow.state)) != 1 {
		oidcFail(w, r, &oidcError{http.StatusBadRequest, "Login state does not match", nil})
		return
	}
	if code := query.Get("error"); code != "" {
		oidcFail(w, r, &oidcError{http.StatusUnauthorized, "The identity provider refused the login", errors.New(code)})
		return
	}
	claims, err := h.verifiedClaims(ctx, query.Get("code"), flow)
	if err != nil {
		oidcFail(w, r, err)
		return
	}
	user, err := h.findOrCreateUser(ctx, claims)
	if err != nil {
		oidcFail(w, r, err)
		return
	}
	token, err := auth.CreateToken(user)
	if err != nil {
		oidcFail(w, r, err)
		return
	}
	if err := h.ds.User().UpdateLastLoginAt(ctx, user.ID); err != nil {
		log.Error(ctx, "OIDC: could not update LastLoginAt", "user", user.UserName, err)
	}
	log.Info(ctx, "OIDC: user logged in", "user", user.UserName)
	setOIDCCookie(w, oidcSessionCookie, token, oidcSessionTTL)
	// Fixed destination: nothing in the request can choose where this goes
	http.Redirect(w, r, path.Join(conf.Server().BasePath, consts.URLPathUI)+"/", http.StatusSeeOther)
}

// verifiedClaims redeems the code and returns claims only from a fully verified ID token.
func (h *oidcHandler) verifiedClaims(ctx context.Context, code string, flow oidcFlow) (map[string]any, error) {
	p, err := h.getProvider(ctx)
	if err != nil {
		return nil, err
	}
	ctx = oidcContext(ctx)
	rejected := func(cause error) error {
		return &oidcError{http.StatusUnauthorized, "Could not verify the login with the identity provider", cause}
	}
	token, err := oauthConfig(ctx, p).Exchange(ctx, code, oauth2.VerifierOption(flow.verifier))
	if err != nil {
		return nil, rejected(err)
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok {
		return nil, rejected(errors.New("token response has no id_token"))
	}
	clientID := conf.Server().OIDC.ClientID
	// Verify checks signature, issuer, audience and expiry, but leaves the nonce to the caller
	idToken, err := p.VerifierContext(ctx, &oidc.Config{ClientID: clientID}).Verify(ctx, raw)
	if err != nil {
		return nil, rejected(err)
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(flow.nonce)) != 1 {
		return nil, rejected(errors.New("nonce mismatch"))
	}
	var claims map[string]any
	if err := idToken.Claims(&claims); err != nil {
		return nil, rejected(err)
	}
	if azp, ok := claims["azp"]; (ok || len(idToken.Audience) > 1) && azp != clientID {
		return nil, rejected(errors.New("token was issued to another client"))
	}
	return claims, nil
}

func (h *oidcHandler) findOrCreateUser(ctx context.Context, claims map[string]any) (*model.User, error) {
	claim := conf.Server().OIDC.UserClaim
	username, _ := claims[claim].(string)
	if username == "" {
		return nil, &oidcError{http.StatusForbidden, fmt.Sprintf("The ID token has no %q claim", claim), nil}
	}
	if claim == "email" && claims["email_verified"] != true {
		return nil, &oidcError{http.StatusForbidden, "Your email address is not verified by the identity provider", nil}
	}
	repo := h.ds.User()
	user, err := repo.FindByUsernameWithPassword(ctx, username)
	if !errors.Is(err, model.ErrNotFound) {
		return user, err
	}
	if !conf.Server().OIDC.AutoCreateUsers {
		return nil, &oidcError{http.StatusForbidden,
			fmt.Sprintf("There is no Navidrome user named %q. Ask your administrator to create it", username), nil}
	}
	count, err := repo.CountAll(ctx)
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, &oidcError{http.StatusForbidden, "Create the Navidrome admin account before using this login", nil}
	}
	name, _ := claims["name"].(string)
	email, _ := claims["email"].(string)
	newUser := model.User{
		ID:          id.NewRandom(),
		UserName:    username,
		Name:        cmp.Or(name, username),
		Email:       email,
		NewPassword: consts.PasswordAutogenPrefix + id.NewRandom(),
	}
	log.Warn(ctx, "OIDC: creating user", "user", username)
	if err := repo.Put(ctx, &newUser); err != nil {
		return nil, fmt.Errorf("creating user: %w", err)
	}
	return repo.FindByUsernameWithPassword(ctx, username)
}

// handleLoginFromOIDC trades the cookie set by the callback for the auth payload the UI stores.
func handleLoginFromOIDC(ds model.DataStore, w http.ResponseWriter, r *http.Request) map[string]any {
	if !conf.Server().OIDC.Enabled {
		return nil
	}
	cookie, err := r.Cookie(oidcSessionCookie)
	if err != nil {
		return nil
	}
	setOIDCCookie(w, oidcSessionCookie, "", 0)
	claims, err := auth.Validate(cookie.Value)
	if err != nil {
		log.Warn(r.Context(), "OIDC: invalid session cookie", err)
		return nil
	}
	user, err := ds.User().FindByUsernameWithPassword(r.Context(), claims.Subject)
	if err == nil {
		err = auth.CheckClaims(claims, *user, auth.AudienceNative)
	}
	if err != nil {
		log.Warn(r.Context(), "OIDC: rejected session cookie", "user", claims.Subject, err)
		return nil
	}
	payload := buildAuthPayload(user)
	payload["token"] = cookie.Value
	return payload
}

func readOIDCFlow(r *http.Request) (oidcFlow, error) {
	var flow oidcFlow
	cookie, err := r.Cookie(oidcFlowCookie)
	if err != nil {
		return flow, err
	}
	token, err := auth.DecodeAndVerifyToken(cookie.Value)
	if err != nil {
		return flow, err
	}
	audience, _ := token.Audience()
	if !slices.Contains(audience, oidcFlowAudience) {
		return flow, errors.New("not a login flow token")
	}
	err = errors.Join(token.Get("state", &flow.state), token.Get("nonce", &flow.nonce), token.Get("verifier", &flow.verifier))
	if err == nil && (flow.state == "" || flow.nonce == "" || flow.verifier == "") {
		err = errors.New("incomplete login flow token")
	}
	return flow, err
}

// setOIDCCookie deletes the cookie when value is empty.
func setOIDCCookie(w http.ResponseWriter, name, value string, ttl time.Duration) {
	maxAge := int(ttl.Seconds())
	if value == "" {
		maxAge = -1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

func oidcFail(w http.ResponseWriter, r *http.Request, err error) {
	var e *oidcError
	if !errors.As(err, &e) {
		e = &oidcError{http.StatusInternalServerError, "Login failed because of a server error", err}
	}
	log.Warn(r.Context(), "OIDC: login failed", "reason", e.message, "cause", e.cause)
	// Plain text, so values taken from the token cannot inject markup
	http.Error(w, e.message+". Return to Navidrome to try again.", e.status)
}
