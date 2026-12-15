package number_test

import (
	"testing"

	"github.com/navidrome/navidrome/utils/number"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestNumber(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Number Suite")
}

var _ = Describe("number package", func() {
	Describe("ParseInt", func() {
		It("should parse a string into an int", func() {
			Expect(number.ParseInt[int64]("123")).To(Equal(int64(123)))
		})
	})
})
