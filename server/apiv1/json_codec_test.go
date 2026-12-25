package apiv1

import (
	"bytes"
	"time"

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

	It("sends times in UTC, truncated to exactly 3 fraction digits", func() {
		type stamps struct {
			At    time.Time  `json:"at"`
			Ptr   *time.Time `json:"ptr"`
			NoPtr *time.Time `json:"noPtr"`
		}
		local := time.Date(2026, 12, 6, 22, 29, 33, 806874999, time.FixedZone("EST", -5*3600))
		whole := time.Date(2026, 12, 7, 3, 29, 33, 0, time.UTC)
		b, err := apiJSONCodec{}.Marshal(stamps{At: local, Ptr: &whole})
		Expect(err).ToNot(HaveOccurred())
		Expect(string(b)).To(Equal(`{"at":"2026-12-07T03:29:33.806Z","ptr":"2026-12-07T03:29:33.000Z","noPtr":null}`))
	})

	It("is the codec generated handlers write responses with once a router exists", func() {
		New(realDS, nil)
		var buf bytes.Buffer
		Expect(runtime.JSONMarshalWrite(&buf, sample{})).To(Succeed())
		Expect(buf.String()).To(HavePrefix(`{"list":[]`))
	})
})
