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

	DescribeTable("ParseSize",
		func(input string, expected int64) {
			Expect(number.ParseSize(input)).To(Equal(expected))
		},
		Entry("a decimal unit", "1MB", int64(1000*1000)),
		Entry("a binary unit with a space", "2 KiB", int64(2048)),
		Entry("plain bytes", "1500B", int64(1500)),
		Entry("gibibytes", "1GiB", int64(1<<30)),
		Entry("an empty string", "  ", int64(0)),
	)

	DescribeTable("ParseSize errors",
		func(input string) {
			_, err := number.ParseSize(input)
			Expect(err).To(MatchError(ContainSubstring("invalid size")))
		},
		Entry("not a size", "lots"),
		Entry("negative", "-1MB"),
		Entry("past the int64 range", "9EiB"),
	)
})
