package e2e

import (
	"github.com/navidrome/navidrome/server/subsonic/responses"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("System Endpoints", func() {
	BeforeEach(func() {
		setupTestDB()
	})

	Describe("ping", func() {
		It("returns a successful response", func() {
			resp := doReq("ping")

			Expect(resp.Status).To(Equal(responses.StatusOK))
		})
	})

	Describe("getLicense", func() {
		It("returns a valid license", func() {
			resp := doReq("getLicense")

			Expect(resp.Status).To(Equal(responses.StatusOK))
			Expect(resp.License).ToNot(BeNil())
			Expect(resp.License.Valid).To(BeTrue())
		})
	})

	Describe("getOpenSubsonicExtensions", func() {
		It("returns a list of supported extensions", func() {
			resp := doReq("getOpenSubsonicExtensions")

			Expect(resp.Status).To(Equal(responses.StatusOK))
			Expect(resp.OpenSubsonicExtensions).ToNot(BeNil())
			Expect(*resp.OpenSubsonicExtensions).ToNot(BeEmpty())
		})
	})
})
