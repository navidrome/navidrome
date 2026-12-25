package apiv1

import (
	"net/http"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Bucket filters", func() {
	section := func(field string, tracks ...model.MediaFile) Section {
		GinkgoHelper()
		ctx := GinkgoT().Context()
		api := testClient{ctx: ctx, router: New(realDS, nil)}
		grant := api.setup().Secret
		persistencetest.PutMediaFiles(ctx, realDS, tracks...)
		w := api.call(http.MethodGet, "/api/v1/tracks?sections="+field, grant, nil)
		Expect(w.Code).To(Equal(200), w.Body.String())
		var page TrackList
		decodeJSON(w, &page)
		Expect(page.Sections).To(HaveValue(HaveLen(1)))
		return (*page.Sections)[0]
	}

	It("drops the filter when a normalized title covers different spellings", func() {
		b := section("title", model.MediaFile{ID: "a", Title: "Café", OrderTitle: "cafe"}, model.MediaFile{ID: "b", Title: "Cafe", OrderTitle: "cafe"})
		Expect(b.Count).To(Equal(2))
		Expect(b.Filter).To(BeNil())
	})

	It("keeps the public advisory filter for repeated explicit tracks", func() {
		b := section("explicitStatus", model.MediaFile{ID: "a", ExplicitStatus: "e"}, model.MediaFile{ID: "b", ExplicitStatus: "e"})
		Expect(b.Count).To(Equal(2))
		Expect(b.Filter).To(HaveValue(Equal("explicitStatus:explicit")))
	})

	It("escapes a title that begins with an operator so the filter selects only that title", func() {
		b := section("title", model.MediaFile{ID: "a", Title: "in:A,B", OrderTitle: "in:a,b"})
		Expect(b.Filter).To(HaveValue(Equal("title:eq:in:A,B")))
	})
})
