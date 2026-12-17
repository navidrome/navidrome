package pluginauth

import (
	"context"
	"slices"
	"testing"

	"github.com/navidrome/navidrome/conf/configtest"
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
	logins       []Login
	loginsErr    error
	startResp    StartResponse
	startErr     error
	starts       []StartRequest
	identity     Identity
	callbackErr  error
	callbacks    []CallbackRequest
	allUsers     bool
	allowedUsers []string
}

func (f *fakeProvider) GetLogins(context.Context) ([]Login, error) { return f.logins, f.loginsErr }

func (f *fakeProvider) Start(_ context.Context, req StartRequest) (StartResponse, error) {
	f.starts = append(f.starts, req)
	return f.startResp, f.startErr
}

func (f *fakeProvider) Callback(_ context.Context, req CallbackRequest) (Identity, error) {
	f.callbacks = append(f.callbacks, req)
	return f.identity, f.callbackErr
}

func (f *fakeProvider) AllowsAllUsers() bool { return f.allUsers }

func (f *fakeProvider) AllowsUser(userID string) bool {
	return f.allUsers || slices.Contains(f.allowedUsers, userID)
}

type fakeLoader map[string]*fakeProvider

func (l fakeLoader) PluginNames(capability string) []string {
	if capability != CapabilityAuth {
		return nil
	}
	var names []string
	for name := range l {
		names = append(names, name)
	}
	return names
}

func (l fakeLoader) LoadAuth(name string) (Provider, bool) {
	p, ok := l[name]
	return p, ok
}
