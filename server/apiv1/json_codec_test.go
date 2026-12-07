package apiv1

import (
	"bytes"

	"github.com/oapi-codegen/runtime"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("apiJSONCodec", func() {
	type sample struct {
		List  []string           `json:"list"`
		Tags  *map[string]string `json:"tags,omitempty"`
		Seed  *string            `json:"seed,omitempty"`
		Count int                `json:"count,omitempty"`
		Html  string             `json:"html"`
	}

	It("sends a nil slice as [] and keeps encoding/json's other rules", func() {
		b, err := apiJSONCodec{}.Marshal(sample{Tags: &map[string]string{}, Seed: new(""), Html: "<a>"})
		Expect(err).ToNot(HaveOccurred())
		Expect(string(b)).To(Equal(`{"list":[],"tags":{},"seed":"","html":"\u003ca\u003e"}`))
	})

	It("is the codec generated handlers write responses with once a router exists", func() {
		New(realDS)
		var buf bytes.Buffer
		Expect(runtime.JSONMarshalWrite(&buf, sample{})).To(Succeed())
		Expect(buf.String()).To(HavePrefix(`{"list":[]`))
	})
})
