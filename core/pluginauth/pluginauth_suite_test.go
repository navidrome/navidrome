package pluginauth

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/navidrome/navidrome/conf/configtest"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestPluginAuth(t *testing.T) {
	tests.Init(t, false)
	log.SetLevel(log.LevelFatal)
	persistencetest.Init(t)
	RegisterFailHandler(Fail)
	RunSpecs(t, "Plugin Auth Suite")
}

var _ = configtest.RestoreAfterEachSpec()
var _ = persistencetest.ResetBeforeEachSpec()

// fakeProvider is an Auth plugin whose answers the spec sets, and which records what it was sent.
type fakeProvider struct {
	logins      []Login
	loginsErr   error
	startResp   StartResponse
	startErr    error
	starts      []StartRequest
	identity    auth.ExternalIdentity
	callbackErr error
	callbacks   []CallbackRequest
	policy      auth.AccountPolicy
}

func (f *fakeProvider) GetLogins(context.Context) ([]Login, error) { return f.logins, f.loginsErr }

func (f *fakeProvider) Start(_ context.Context, req StartRequest) (StartResponse, error) {
	f.starts = append(f.starts, req)
	return f.startResp, f.startErr
}

func (f *fakeProvider) Callback(_ context.Context, req CallbackRequest) (auth.ExternalIdentity, error) {
	f.callbacks = append(f.callbacks, req)
	return f.identity, f.callbackErr
}

func (f *fakeProvider) Accounts() auth.AccountPolicy { return f.policy }

type fakeLoader map[string]*fakeProvider

func (l fakeLoader) PluginNames(string) []string { return slices.Collect(maps.Keys(l)) }

func (l fakeLoader) LoadAuth(name string) (Provider, bool) {
	p, ok := l[name]
	return p, ok
}
