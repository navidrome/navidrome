package mpv

import (
	"testing"

	"github.com/navidrome/navidrome/conf/configtest"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/tests"
	"github.com/navidrome/navidrome/tests/fakeproc"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestMain(m *testing.M) { fakeproc.Main(m) }

func TestMPV(t *testing.T) {
	tests.Init(t, false)
	log.SetLevel(log.LevelFatal)
	RegisterFailHandler(Fail)
	RunSpecs(t, "MPV Suite")
}

var _ = configtest.RestoreAfterEachSpec()
