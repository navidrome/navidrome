package plugins

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// mockFunctionChecker implements functionExistsChecker for testing
type mockFunctionChecker struct {
	functions map[string]bool
}

func (m *mockFunctionChecker) FunctionExists(name string) bool {
	return m.functions[name]
}

var _ = Describe("Capabilities", func() {
	Describe("detectCapabilities", func() {
		It("detects MetadataAgent once when plugin exports several of its functions", func() {
			checker := &mockFunctionChecker{
				functions: map[string]bool{
					FuncGetArtistMBID:  true,
					FuncGetArtistURL:   true,
					FuncGetAlbumInfo:   true,
					FuncGetAlbumImages: true,
				},
			}

			Expect(detectCapabilities(checker)).To(ConsistOf(CapabilityMetadataAgent))
		})

		It("returns empty slice when no capability functions are exported", func() {
			checker := &mockFunctionChecker{
				functions: map[string]bool{
					"some_other_function": true,
				},
			}

			Expect(detectCapabilities(checker)).To(BeEmpty())
		})
	})
})
