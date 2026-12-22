package sqlb_test

import (
	"testing"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestSqlb(t *testing.T) {
	tests.Init(t, false)
	log.SetLevel(log.LevelFatal)
	RegisterFailHandler(Fail)
	RunSpecs(t, "Sqlb Suite")
}

func render(s sqlb.Sqlizer) (string, []any) {
	GinkgoHelper()
	sql, args, err := s.ToSQL()
	Expect(err).ToNot(HaveOccurred())
	return string(sql), args
}
