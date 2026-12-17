package pluginauth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"time"

	"github.com/jellydator/ttlcache/v3"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
)

const (
	LoginTTL         = 10 * time.Minute
	HandoffTTL       = 60 * time.Second
	maxEntries       = 10_000
	getLoginsTimeout = 2 * time.Second
	maxSubjectLength = 255
)

// Error keys the web UI translates. Plugin error text never reaches the browser.
const (
	ErrorKeyNotAllowed = "not_allowed"
	ErrorKeyFailed     = "failed"
)

var (
	ErrUnknownLogin = errors.New("unknown plugin login")
	ErrNotAllowed   = errors.New("login not allowed")
	ErrInvalidLogin = errors.New("invalid or expired login")
)

var loginIDRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// Button is one login button on the login page.
type Button struct {
	Plugin string
	Login  string
	Label  string
}

// Handoff carries the outcome of a login to the web UI, either a user or an error key.
type Handoff struct {
	UserID string
	Error  string
}

type loginRecord struct {
	plugin      string
	login       string
	state       string
	keep        string
	callbackURL string
}

// Service runs plugin logins. Logins in progress live in memory: a restart only means "click again".
type Service struct {
	ds       model.DataStore
	loader   PluginLoader
	records  *ttlcache.Cache[string, loginRecord]
	handoffs *ttlcache.Cache[string, Handoff]
}

func New(ds model.DataStore, loader PluginLoader) *Service {
	return &Service{
		ds:     ds,
		loader: loader,
		records: ttlcache.New(ttlcache.WithTTL[string, loginRecord](LoginTTL),
			ttlcache.WithCapacity[string, loginRecord](maxEntries), ttlcache.WithDisableTouchOnHit[string, loginRecord]()),
		handoffs: ttlcache.New(ttlcache.WithTTL[string, Handoff](HandoffTTL),
			ttlcache.WithCapacity[string, Handoff](maxEntries), ttlcache.WithDisableTouchOnHit[string, Handoff]()),
	}
}

// Buttons lists the logins of every loaded Auth plugin. A plugin that fails is logged and skipped.
func (s *Service) Buttons(ctx context.Context) []Button {
	if s.loader == nil {
		return nil
	}
	names := s.loader.PluginNames(CapabilityAuth)
	slices.Sort(names)
	var buttons []Button
	for _, name := range names {
		provider, ok := s.loader.LoadAuth(name)
		if !ok {
			continue
		}
		logins, err := s.logins(ctx, name, provider)
		if err != nil {
			log.Warn(ctx, "Could not get plugin logins", "plugin", name, err)
			continue
		}
		for _, l := range logins {
			buttons = append(buttons, Button{Plugin: name, Login: l.ID, Label: l.Label})
		}
	}
	return buttons
}

// logins returns the plugin's logins with a valid ID.
func (s *Service) logins(ctx context.Context, name string, provider Provider) ([]Login, error) {
	ctx, cancel := context.WithTimeout(ctx, getLoginsTimeout)
	defer cancel()
	logins, err := provider.GetLogins(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(logins, func(l Login) bool {
		if !loginIDRe.MatchString(l.ID) {
			log.Warn(ctx, "Ignoring plugin login with an invalid id", "plugin", name, "login", l.ID)
			return true
		}
		return false
	}), nil
}

func (s *Service) find(ctx context.Context, pluginName, loginID string) (Provider, Login, error) {
	if s.loader == nil {
		return nil, Login{}, ErrUnknownLogin
	}
	provider, ok := s.loader.LoadAuth(pluginName)
	if !ok {
		return nil, Login{}, ErrUnknownLogin
	}
	logins, err := s.logins(ctx, pluginName, provider)
	if err != nil {
		return nil, Login{}, err
	}
	i := slices.IndexFunc(logins, func(l Login) bool { return l.ID == loginID })
	if i < 0 {
		return nil, Login{}, ErrUnknownLogin
	}
	return provider, logins[i], nil
}

// Begin starts a login and returns the id of its record and the identity provider URL.
func (s *Service) Begin(ctx context.Context, pluginName, loginID, callbackURL string) (recordID, redirectURL string, err error) {
	provider, _, err := s.find(ctx, pluginName, loginID)
	if err != nil {
		return "", "", err
	}
	rec := loginRecord{plugin: pluginName, login: loginID, state: randomToken(), callbackURL: callbackURL}
	resp, err := provider.Start(ctx, StartRequest{LoginID: loginID, CallbackURL: callbackURL, State: rec.state})
	if err != nil {
		return "", "", fmt.Errorf("starting login: %w", err)
	}
	if u, err := url.Parse(resp.RedirectURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", fmt.Errorf("plugin returned an invalid redirect URL %q", resp.RedirectURL)
	}
	rec.keep = resp.Keep
	recordID = randomToken()
	s.records.Set(recordID, rec, ttlcache.DefaultTTL)
	return recordID, resp.RedirectURL, nil
}

// Finish completes the login named by recordID, which can be used only once, and returns its user.
func (s *Service) Finish(ctx context.Context, recordID, pluginName, loginID string, query map[string]string) (*model.User, error) {
	item, ok := s.records.GetAndDelete(recordID)
	if !ok {
		return nil, ErrInvalidLogin
	}
	rec := item.Value()
	if rec.plugin != pluginName || rec.login != loginID ||
		subtle.ConstantTimeCompare([]byte(rec.state), []byte(query["state"])) != 1 {
		return nil, ErrInvalidLogin
	}
	provider, login, err := s.find(ctx, pluginName, loginID)
	if err != nil {
		return nil, err
	}
	identity, err := provider.Callback(ctx, CallbackRequest{LoginID: loginID, CallbackURL: rec.callbackURL, Query: query, Keep: rec.keep})
	if err != nil {
		return nil, fmt.Errorf("finishing login: %w", err)
	}
	if identity.Subject == "" || len(identity.Subject) > maxSubjectLength || identity.Username == "" {
		return nil, errors.New("plugin returned an invalid subject or username")
	}
	return s.resolveUser(ctx, provider, pluginName, login, identity)
}

// NewHandoff stores the outcome of a login for the web UI and returns its single-use code.
func (s *Service) NewHandoff(userID string, err error) string {
	h := Handoff{UserID: userID}
	switch {
	case errors.Is(err, ErrNotAllowed):
		h = Handoff{Error: ErrorKeyNotAllowed}
	case err != nil || userID == "":
		h = Handoff{Error: ErrorKeyFailed}
	}
	code := randomToken()
	s.handoffs.Set(code, h, ttlcache.DefaultTTL)
	return code
}

// TakeHandoff returns the handoff stored under code and removes it.
func (s *Service) TakeHandoff(code string) (Handoff, bool) {
	item, ok := s.handoffs.GetAndDelete(code)
	if !ok {
		return Handoff{}, false
	}
	return item.Value(), true
}

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
