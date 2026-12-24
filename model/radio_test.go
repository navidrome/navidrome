package model_test

import (
	"time"

	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Radio", func() {
	Describe("CoverArtID", func() {
		It("returns a radio artwork ID", func() {
			r := model.Radio{ID: "rd-1", UpdatedAt: time.Now()}
			artID := r.CoverArtID()
			Expect(artID.Kind).To(Equal(model.KindRadioArtwork))
			Expect(artID.ID).To(Equal("rd-1"))
			Expect(artID.LastUpdate.IsZero()).To(BeTrue())
		})
	})
})
