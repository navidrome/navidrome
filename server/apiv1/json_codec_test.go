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

	It("sends times in UTC, in whole seconds", func() {
		type stamps struct {
			At    time.Time  `json:"at"`
			Ptr   *time.Time `json:"ptr"`
			NoPtr *time.Time `json:"noPtr"`
		}
		local := time.Date(2026, 12, 6, 22, 29, 33, 806874000, time.FixedZone("EST", -5*3600))
		b, err := apiJSONCodec{}.Marshal(stamps{At: local, Ptr: &local})
		Expect(err).ToNot(HaveOccurred())
		Expect(string(b)).To(Equal(`{"at":"2026-12-07T03:29:33Z","ptr":"2026-12-07T03:29:33Z","noPtr":null}`))
	})

	It("is the codec generated handlers write responses with once a router exists", func() {
		New(realDS)
		var buf bytes.Buffer
		Expect(runtime.JSONMarshalWrite(&buf, sample{})).To(Succeed())
		Expect(buf.String()).To(HavePrefix(`{"list":[]`))
	})
})
