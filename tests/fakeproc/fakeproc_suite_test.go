package fakeproc_test

import (
	"testing"

	"github.com/navidrome/navidrome/tests/fakeproc"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestMain(m *testing.M) { fakeproc.Main(m) }

func TestFakeProc(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "FakeProc Suite")
}
