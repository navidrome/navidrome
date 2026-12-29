package subsonic

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Radio", func() {
	var api *Router
	var ds model.DataStore
	var ctx context.Context

	putRadios := func(radios ...model.Radio) {
		GinkgoHelper()
		adminCtx := request.WithUser(ctx, model.User{ID: "admin-id", IsAdmin: true})
		for i := range radios {
			Expect(ds.Radio().Put(adminCtx, &radios[i])).To(Succeed())
		}
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		ds = persistence.New(db.Db())
		auth.Init(ctx, ds)
		api = &Router{ds: ds}
	})

	Describe("GetInternetRadios", func() {
		BeforeEach(func() {
			putRadios(
				model.Radio{ID: "rd-1", Name: "Radio 1", StreamUrl: "http://stream1.example.com", HomePageUrl: "http://home1.example.com", UploadedImage: "rd-1_cover.jpg"},
				model.Radio{ID: "rd-2", Name: "Radio 2", StreamUrl: "http://stream2.example.com"},
			)
		})

		It("returns all radios with basic fields", func() {
			r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/rest/getInternetRadios", nil)
			r = r.WithContext(ctx)

			response, err := api.GetInternetRadios(r)

			Expect(err).ToNot(HaveOccurred())
			Expect(response.InternetRadioStations).ToNot(BeNil())
			Expect(response.InternetRadioStations.Radios).To(HaveLen(2))
			Expect(response.InternetRadioStations.Radios[0].ID).To(Equal("rd-1"))
			Expect(response.InternetRadioStations.Radios[0].Name).To(Equal("Radio 1"))
			Expect(response.InternetRadioStations.Radios[0].StreamUrl).To(Equal("http://stream1.example.com"))
			Expect(response.InternetRadioStations.Radios[0].HomepageUrl).To(Equal("http://home1.example.com"))
			Expect(response.InternetRadioStations.Radios[1].ID).To(Equal("rd-2"))
			Expect(response.InternetRadioStations.Radios[1].HomepageUrl).To(BeEmpty())
		})

		It("does not expose the star, rating or plays of a station", func() {
			user := model.User{ID: "u1", UserName: "u1"}
			putUsers(ctx, ds, user)
			ctx = request.WithUser(ctx, user)
			Expect(ds.Radio().SetStar(ctx, true, "rd-2")).To(Succeed())
			Expect(ds.Radio().SetRating(ctx, 5, "rd-2")).To(Succeed())
			Expect(ds.Radio().IncPlayCount(ctx, "rd-2", time.Now())).To(Succeed())
			r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/rest/getInternetRadios", nil)

			response, err := api.GetInternetRadios(r)

			Expect(err).ToNot(HaveOccurred())
			Expect(json.Marshal(response.InternetRadioStations.Radios[1])).To(MatchJSON(
				`{"id":"rd-2","name":"Radio 2","streamUrl":"http://stream2.example.com"}`))
		})

		Context("with a non-legacy client", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) { c.Subsonic.LegacyClients = "legacy-client" })
				player := model.Player{Client: "modern-client"}
				ctx = request.WithPlayer(ctx, player)
			})

			It("includes coverArt from UploadedImage", func() {
				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/rest/getInternetRadios", nil)
				r = r.WithContext(ctx)

				response, err := api.GetInternetRadios(r)

				Expect(err).ToNot(HaveOccurred())
				Expect(response.InternetRadioStations.Radios).To(HaveLen(2))
				Expect(response.InternetRadioStations.Radios[0].OpenSubsonicRadio).ToNot(BeNil())
				Expect(response.InternetRadioStations.Radios[0].CoverArt).To(Equal("ra-rd-1"))
				Expect(response.InternetRadioStations.Radios[1].OpenSubsonicRadio).ToNot(BeNil())
				Expect(response.InternetRadioStations.Radios[1].CoverArt).To(BeEmpty())
			})

			It("suffixes coverArt with the content hash when resolved and omits it when known absent", func() {
				putRadios(
					model.Radio{ID: "rd-1", Name: "Radio 1", StreamUrl: "http://stream1.example.com", UploadedImage: "rd-1_cover.jpg"},
					model.Radio{ID: "rd-2", Name: "Radio 2", StreamUrl: "http://stream2.example.com", UploadedImage: "rd-2_cover.jpg"},
				)
				putItemArtwork(ctx, ds, model.KindRadioArtwork, "rd-1", "0123456789abcdef")
				putItemArtwork(ctx, ds, model.KindRadioArtwork, "rd-2", "")
				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/rest/getInternetRadios", nil)
				r = r.WithContext(ctx)

				response, err := api.GetInternetRadios(r)

				Expect(err).ToNot(HaveOccurred())
				Expect(response.InternetRadioStations.Radios[0].CoverArt).To(Equal("ra-rd-1_0123456789abcdef"))
				Expect(response.InternetRadioStations.Radios[1].CoverArt).To(BeEmpty())
			})
		})

		Context("with a legacy client", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) { c.Subsonic.LegacyClients = "legacy-client" })
				player := model.Player{Client: "legacy-client"}
				ctx = request.WithPlayer(ctx, player)
			})

			It("does not include coverArt", func() {
				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/rest/getInternetRadios", nil)
				r = r.WithContext(ctx)

				response, err := api.GetInternetRadios(r)

				Expect(err).ToNot(HaveOccurred())
				Expect(response.InternetRadioStations.Radios).To(HaveLen(2))
				Expect(response.InternetRadioStations.Radios[0].OpenSubsonicRadio).To(BeNil())
				Expect(response.InternetRadioStations.Radios[1].OpenSubsonicRadio).To(BeNil())
			})
		})

		Context("when no player in context", func() {
			It("does not include coverArt (empty client matches legacy list)", func() {
				conf.Update(func(c *conf.Options) { c.Subsonic.LegacyClients = "legacy-client" })

				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/rest/getInternetRadios", nil)
				r = r.WithContext(ctx)

				response, err := api.GetInternetRadios(r)

				Expect(err).ToNot(HaveOccurred())
				Expect(response.InternetRadioStations.Radios[0].OpenSubsonicRadio).To(BeNil())
			})
		})

		Context("when legacy clients list is empty", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) { c.Subsonic.LegacyClients = "" })
				player := model.Player{Client: "any-client"}
				ctx = request.WithPlayer(ctx, player)
			})

			It("includes coverArt for all clients", func() {
				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/rest/getInternetRadios", nil)
				r = r.WithContext(ctx)

				response, err := api.GetInternetRadios(r)

				Expect(err).ToNot(HaveOccurred())
				Expect(response.InternetRadioStations.Radios[0].OpenSubsonicRadio).ToNot(BeNil())
				Expect(response.InternetRadioStations.Radios[0].CoverArt).To(Equal("ra-rd-1"))
			})
		})

		It("returns error when repository fails", func() {
			api = &Router{ds: persistencetest.Stub(ds, persistencetest.Repos{Radio: func(r model.RadioRepository) model.RadioRepository {
				return failingRadioRepo{r}
			}})}

			r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/rest/getInternetRadios", nil)
			r = r.WithContext(ctx)

			_, err := api.GetInternetRadios(r)
			Expect(err).To(HaveOccurred())
		})
	})
})

type failingRadioRepo struct{ model.RadioRepository }

func (failingRadioRepo) GetAll(context.Context, ...model.QueryOptions) (model.Radios, error) {
	return nil, errors.New("db error")
}
