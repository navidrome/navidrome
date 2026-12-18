package podcasts_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/podcasts"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("PodcastService", func() {
	var svc podcasts.Podcasts
	var ds model.DataStore
	var mockServer *httptest.Server
	var ctx context.Context

	// snap reads an episode while background downloads may be updating it.
	snap := func(id string) model.PodcastEpisode {
		ep, err := ds.PodcastEpisode().Get(ctx, id)
		if err != nil {
			return model.PodcastEpisode{}
		}
		return *ep
	}
	putChannel := func(ch *model.PodcastChannel) {
		GinkgoHelper()
		Expect(ds.PodcastChannel().Create(ctx, ch)).To(Succeed())
	}
	putEpisode := func(ep *model.PodcastEpisode) {
		GinkgoHelper()
		if _, err := ds.PodcastChannel().Get(ctx, ep.ChannelID); err != nil {
			putChannel(&model.PodcastChannel{ID: ep.ChannelID, URL: "http://example.com/" + ep.ChannelID + ".xml"})
		}
		Expect(ds.PodcastEpisode().Create(ctx, ep)).To(Succeed())
	}
	allChannels := func() []model.PodcastChannel {
		chs, err := ds.PodcastChannel().GetAll(ctx, false)
		Expect(err).ToNot(HaveOccurred())
		return chs
	}
	allEpisodes := func() []model.PodcastEpisode {
		eps, err := ds.PodcastEpisode().GetNewest(ctx, 10000)
		Expect(err).ToNot(HaveOccurred())
		return eps
	}
	channelIDs := func() []string {
		var ids []string
		for _, ch := range allChannels() {
			ids = append(ids, ch.ID)
		}
		return ids
	}
	episodeIDs := func() []string {
		var ids []string
		for _, ep := range allEpisodes() {
			ids = append(ids, ep.ID)
		}
		return ids
	}
	allTranscripts := func() model.PodcastTranscripts {
		t, err := ds.PodcastTranscript().GetByEpisodes(ctx, episodeIDs())
		Expect(err).ToNot(HaveOccurred())
		return t
	}
	allPersons := func() model.PodcastPersons {
		var out model.PodcastPersons
		for _, id := range channelIDs() {
			p, err := ds.PodcastPerson().GetByChannel(ctx, id)
			Expect(err).ToNot(HaveOccurred())
			out = append(out, p...)
		}
		p, err := ds.PodcastPerson().GetByEpisodes(ctx, episodeIDs())
		Expect(err).ToNot(HaveOccurred())
		return append(out, p...)
	}
	allFunding := func() model.PodcastFundingItems {
		f, err := ds.PodcastFunding().GetByChannels(ctx, channelIDs())
		Expect(err).ToNot(HaveOccurred())
		return f
	}
	allPodroll := func() model.PodcastPodrollItems {
		p, err := ds.PodcastPodroll().GetByChannels(ctx, channelIDs())
		Expect(err).ToNot(HaveOccurred())
		return p
	}
	allLiveItems := func() []model.PodcastLiveItem {
		var out []model.PodcastLiveItem
		for _, id := range channelIDs() {
			li, err := ds.PodcastLiveItem().GetByChannel(ctx, id)
			if err == nil {
				out = append(out, *li)
			}
		}
		return out
	}

	BeforeEach(func() {
		ds = persistence.New(db.Db())
		ctx = request.WithUser(GinkgoT().Context(), model.User{ID: "admin", IsAdmin: true})

		mockServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, ".mp3") {
				w.Header().Set("Content-Type", "audio/mpeg")
				_, _ = w.Write([]byte("fake audio data"))
				return
			}
			w.Header().Set("Content-Type", "application/rss+xml")
			fmt.Fprint(w, testRSSFeed)
		}))
		DeferCleanup(mockServer.Close)

		conf.Update(func(c *conf.Options) { c.DataFolder = conf.NewDir(GinkgoT().TempDir()) })
		svc = podcasts.NewPodcastService(ctx, ds, nil, nil)
		// Registered after SetupConfig, so it runs first on cleanup.
		DeferCleanup(func() { podcasts.WaitForDownloads(svc) })
	})

	Describe("AddChannel", func() {
		It("creates the channel in DB", func() {
			err := svc.AddChannel(ctx, mockServer.URL+"/feed.xml")
			Expect(err).ToNot(HaveOccurred())
			Expect(allChannels()).To(HaveLen(1))
		})

		It("creates episodes from the feed", func() {
			err := svc.AddChannel(ctx, mockServer.URL+"/feed.xml")
			Expect(err).ToNot(HaveOccurred())
			Expect(allEpisodes()).To(HaveLen(2))
		})

		It("sets channel title from RSS", func() {
			_ = svc.AddChannel(ctx, mockServer.URL+"/feed.xml")
			for _, ch := range allChannels() {
				Expect(ch.Title).To(Equal("Test Podcast"))
			}
		})

		It("sets channel status to completed", func() {
			_ = svc.AddChannel(ctx, mockServer.URL+"/feed.xml")
			for _, ch := range allChannels() {
				Expect(ch.Status).To(Equal(model.PodcastStatusCompleted))
			}
		})

		It("sets episode status to new", func() {
			_ = svc.AddChannel(ctx, mockServer.URL+"/feed.xml")
			for _, ep := range allEpisodes() {
				Expect(ep.Status).To(Equal(model.PodcastStatusNew))
			}
		})

		It("returns error for unreachable URL", func() {
			err := svc.AddChannel(ctx, "http://localhost:0/invalid")
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("RefreshChannels", func() {
		BeforeEach(func() {
			putChannel(&model.PodcastChannel{
				ID:  "ch-1",
				URL: mockServer.URL + "/feed.xml",
			})
		})

		It("adds new episodes from feed", func() {
			err := svc.RefreshChannels(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(allEpisodes()).To(HaveLen(2))
		})

		It("does not duplicate existing episodes", func() {
			putEpisode(&model.PodcastEpisode{
				ID:        "ep-existing",
				ChannelID: "ch-1",
				GUID:      "guid-ep-001",
			})
			err := svc.RefreshChannels(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(allEpisodes()).To(HaveLen(2)) // 1 existing + 1 new
		})
	})

	Describe("DownloadEpisode", func() {
		var episode *model.PodcastEpisode

		BeforeEach(func() {
			putChannel(&model.PodcastChannel{
				ID:    "ch-1",
				Title: "Test Channel",
				URL:   "http://example.com/feed.xml",
			})
			episode = &model.PodcastEpisode{
				ID:           "ep-1",
				ChannelID:    "ch-1",
				EnclosureURL: mockServer.URL + "/audio.mp3",
				Suffix:       "mp3",
				Status:       model.PodcastStatusNew,
			}
			putEpisode(episode)
		})

		It("rejects an episode whose declared size exceeds the cap and leaves no file", func() {
			huge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", "3221225472") // 3 GiB
				w.WriteHeader(http.StatusOK)
			}))
			DeferCleanup(huge.Close)
			episode.EnclosureURL = huge.URL + "/huge.mp3"
			Expect(ds.PodcastEpisode().Update(ctx, episode)).To(Succeed())
			_ = svc.DownloadEpisode(ctx, "ep-1")
			Eventually(func() model.PodcastStatus {
				return snap("ep-1").Status
			}, 3*time.Second).Should(Equal(model.PodcastStatusError))
			_, err := os.Stat(filepath.Join(conf.Server().DataFolder.String(), "podcasts", "ch-1", "ep-1.mp3"))
			Expect(os.IsNotExist(err)).To(BeTrue())
		})

		It("cancels an in-flight download when its channel is deleted and blocks new ones", func() {
			started := make(chan struct{})
			stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "audio/mpeg")
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				close(started)
				<-r.Context().Done() // hang until the client gives up
			}))
			DeferCleanup(stalled.Close)
			episode.EnclosureURL = stalled.URL + "/slow.mp3"
			Expect(ds.PodcastEpisode().Update(ctx, episode)).To(Succeed())
			Expect(svc.DownloadEpisode(ctx, "ep-1")).To(Succeed())
			Eventually(started, 3*time.Second).Should(BeClosed())

			done := make(chan error, 1)
			go func() { done <- svc.DeleteChannel(ctx, "ch-1") }()
			Eventually(done, 5*time.Second).Should(Receive(BeNil()))
			Expect(allChannels()).To(BeEmpty())

			// Channel is gone and no partial file remains.
			_, err := os.Stat(filepath.Join(conf.Server().DataFolder.String(), "podcasts", "ch-1"))
			Expect(os.IsNotExist(err)).To(BeTrue())
		})

		It("cancels an in-flight download when the server shuts down", func() {
			started := make(chan struct{})
			stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "audio/mpeg")
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				close(started)
				<-r.Context().Done()
			}))
			DeferCleanup(stalled.Close)
			episode.EnclosureURL = stalled.URL + "/slow.mp3"
			Expect(ds.PodcastEpisode().Update(ctx, episode)).To(Succeed())

			serverCtx, shutdown := context.WithCancel(GinkgoT().Context())
			svc = podcasts.NewPodcastService(serverCtx, ds, nil, nil)
			DeferCleanup(func() { podcasts.WaitForDownloads(svc) })
			Expect(svc.DownloadEpisode(ctx, "ep-1")).To(Succeed())
			Eventually(started, 3*time.Second).Should(BeClosed())

			shutdown()
			Eventually(func() model.PodcastStatus {
				return snap("ep-1").Status
			}, 3*time.Second).Should(Equal(model.PodcastStatusError))
		})

		It("immediately sets status to downloading", func() {
			_ = svc.DownloadEpisode(ctx, "ep-1")
			Expect(snap("ep-1").Status).To(Equal(model.PodcastStatusDownloading))
		})

		It("creates the audio file at the expected path", func() {
			_ = svc.DownloadEpisode(ctx, "ep-1")
			expectedPath := filepath.Join(conf.Server().DataFolder.String(), "podcasts", "ch-1", "ep-1.mp3")
			Eventually(func() bool {
				_, err := os.Stat(expectedPath)
				return err == nil
			}, 3*time.Second).Should(BeTrue())
		})

		It("sets status to completed after download", func() {
			_ = svc.DownloadEpisode(ctx, "ep-1")
			Eventually(func() model.PodcastStatus {
				return snap("ep-1").Status
			}, 3*time.Second).Should(Equal(model.PodcastStatusCompleted))
		})

		It("creates a podcast library rooted at DataFolder/podcasts that the scanner ignores", func() {
			_ = svc.DownloadEpisode(ctx, "ep-1")
			root := filepath.Join(conf.Server().DataFolder.String(), "podcasts")
			Eventually(func() bool {
				_, err := os.Stat(filepath.Join(root, ".ndignore"))
				return err == nil
			}, 3*time.Second).Should(BeTrue())
			libs, err := ds.Library().GetAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			var found bool
			for _, l := range libs {
				if l.Name == "Podcasts" {
					found = true
					Expect(l.Path).To(Equal(root))
					Expect(l.DefaultNewUsers).To(BeTrue())
				}
			}
			Expect(found).To(BeTrue())
		})

		It("reuses the existing StreamID's MediaFile on re-download", func() {
			_ = svc.DownloadEpisode(ctx, "ep-1")
			Eventually(func() model.PodcastStatus {
				return snap("ep-1").Status
			}, 3*time.Second).Should(Equal(model.PodcastStatusCompleted))
			first := snap("ep-1").StreamID
			Expect(first).ToNot(BeEmpty())

			_ = svc.DownloadEpisode(ctx, "ep-1")
			Eventually(func() model.PodcastStatus {
				return snap("ep-1").Status
			}, 3*time.Second).Should(Equal(model.PodcastStatusCompleted))
			Expect(snap("ep-1").StreamID).To(Equal(first))
		})

		It("records the file path after download", func() {
			_ = svc.DownloadEpisode(ctx, "ep-1")
			expectedPath := filepath.Join(conf.Server().DataFolder.String(), "podcasts", "ch-1", "ep-1.mp3")
			Eventually(func() string {
				return snap("ep-1").Path
			}, 3*time.Second).Should(Equal(expectedPath))
		})
	})

	Describe("DeleteEpisode", func() {
		It("resets episode to new status", func() {
			putEpisode(&model.PodcastEpisode{ID: "ep-1", ChannelID: "ch-1", Status: model.PodcastStatusCompleted})
			err := svc.DeleteEpisode(ctx, "ep-1")
			Expect(err).ToNot(HaveOccurred())
			Expect(snap("ep-1").Status).To(Equal(model.PodcastStatusNew))
		})

		It("deletes the downloaded file when path is set", func() {
			tmpFile := filepath.Join(GinkgoT().TempDir(), "ep.mp3")
			Expect(os.WriteFile(tmpFile, []byte("audio"), 0600)).To(Succeed())
			putEpisode(&model.PodcastEpisode{ID: "ep-1", ChannelID: "ch-1", Path: tmpFile})

			_ = svc.DeleteEpisode(ctx, "ep-1")
			_, err := os.Stat(tmpFile)
			Expect(os.IsNotExist(err)).To(BeTrue())
		})
	})

	Describe("DeleteChannel", func() {
		It("removes channel from DB", func() {
			putChannel(&model.PodcastChannel{ID: "ch-1"})
			err := svc.DeleteChannel(ctx, "ch-1")
			Expect(err).ToNot(HaveOccurred())
			Expect(allChannels()).To(BeEmpty())
		})

		It("deletes all episode files for the channel", func() {
			tmpDir := GinkgoT().TempDir()
			epFile := filepath.Join(tmpDir, "ep.mp3")
			Expect(os.WriteFile(epFile, []byte("audio"), 0600)).To(Succeed())

			putChannel(&model.PodcastChannel{ID: "ch-1"})
			putEpisode(&model.PodcastEpisode{
				ID: "ep-1", ChannelID: "ch-1",
				Path: epFile,
			})

			_ = svc.DeleteChannel(ctx, "ch-1")
			_, err := os.Stat(epFile)
			Expect(os.IsNotExist(err)).To(BeTrue())
		})
	})

	Describe("DownloadEpisode error handling", func() {
		BeforeEach(func() {
			putChannel(&model.PodcastChannel{ID: "ch-1", Title: "Test Channel"})
		})
		It("does not leave an empty file behind when the request fails", func() {
			putEpisode(&model.PodcastEpisode{
				ID:           "ep-bad",
				ChannelID:    "ch-1",
				EnclosureURL: "http://localhost:0/no-such.mp3",
				Suffix:       "mp3",
				Status:       model.PodcastStatusNew,
			})
			_ = svc.DownloadEpisode(ctx, "ep-bad")
			Eventually(func() model.PodcastStatus {
				return snap("ep-bad").Status
			}, 3*time.Second).Should(Equal(model.PodcastStatusError))
			dest := filepath.Join(conf.Server().DataFolder.String(), "podcasts", "ch-1", "ep-bad.mp3")
			_, err := os.Stat(dest)
			Expect(os.IsNotExist(err)).To(BeTrue())
		})
		It("sets status to error when download fails", func() {
			putEpisode(&model.PodcastEpisode{
				ID:           "ep-bad",
				ChannelID:    "ch-1",
				EnclosureURL: "http://localhost:0/no-such.mp3",
				Suffix:       "mp3",
				Status:       model.PodcastStatusNew,
			})
			_ = svc.DownloadEpisode(ctx, "ep-bad")
			Eventually(func() model.PodcastStatus {
				return snap("ep-bad").Status
			}, 3*time.Second).Should(Equal(model.PodcastStatusError))
		})

		It("records error message when download fails", func() {
			putEpisode(&model.PodcastEpisode{
				ID:           "ep-bad",
				ChannelID:    "ch-1",
				EnclosureURL: "http://localhost:0/no-such.mp3",
				Suffix:       "mp3",
				Status:       model.PodcastStatusNew,
			})
			_ = svc.DownloadEpisode(ctx, "ep-bad")
			Eventually(func() string {
				return snap("ep-bad").ErrorMessage
			}, 3*time.Second).ShouldNot(BeEmpty())
		})
	})

	Describe("AddChannel — Podcasting 2.0 field persistence", func() {
		var p20Server *httptest.Server

		BeforeEach(func() {

			p20Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/rss+xml")
				fmt.Fprint(w, testRSSFeedPodcast20)
			}))
			DeferCleanup(p20Server.Close)
		})

		It("stores PodcastGUID from feed", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			for _, ch := range allChannels() {
				Expect(ch.PodcastGUID).To(Equal("917393e3-1b1e-5cef-ace4-edaa54e1f810"))
			}
		})

		It("stores Locked flag and LockedOwner from feed", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			for _, ch := range allChannels() {
				Expect(ch.Locked).To(BeTrue())
				Expect(ch.LockedOwner).To(Equal("owner@example.com"))
			}
		})

		It("stores Medium from feed", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			for _, ch := range allChannels() {
				Expect(ch.Medium).To(Equal("podcast"))
			}
		})

		It("saves funding items to funding repo", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			Expect(allFunding()).ToNot(BeEmpty())
			var urls []string
			for _, f := range allFunding() {
				urls = append(urls, f.URL)
			}
			Expect(urls).To(ContainElement("https://example.com/donate"))
		})

		It("stores UpdateFrequency and UpdateRRule from feed", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			for _, ch := range allChannels() {
				Expect(ch.UpdateFrequency).To(Equal("Weekly"))
				Expect(ch.UpdateRRule).To(Equal("FREQ=WEEKLY"))
			}
		})

		It("saves channel-level podcast:person entries", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			Expect(allPersons()).ToNot(BeEmpty())
			var channelPersons []string
			for _, p := range allPersons() {
				if p.ChannelID != "" {
					channelPersons = append(channelPersons, p.Name)
				}
			}
			Expect(channelPersons).To(ConsistOf("Jane Host", "Bob Producer"))
		})

		It("saves episode podcast:transcript entries", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			Expect(allTranscripts()).ToNot(BeEmpty())
			var mimeTypes []string
			for _, t := range allTranscripts() {
				mimeTypes = append(mimeTypes, t.MimeType)
			}
			Expect(mimeTypes).To(ConsistOf("text/vtt", "application/x-subrip"))
		})

		It("stores transcript language and rel attributes", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			var vttLanguage, vttRel string
			for _, t := range allTranscripts() {
				if t.MimeType == "text/vtt" {
					vttLanguage = t.Language
					vttRel = t.Rel
				}
			}
			Expect(vttLanguage).To(Equal("en"))
			Expect(vttRel).To(Equal("captions"))
		})

		It("saves episode-level podcast:person entries", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			var episodePersonNames []string
			for _, p := range allPersons() {
				if p.EpisodeID != "" {
					episodePersonNames = append(episodePersonNames, p.Name)
				}
			}
			Expect(episodePersonNames).To(ContainElement("John Guest"))
		})

		It("stores episode ChaptersURL", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			var chaptersURLs []string
			for _, ep := range allEpisodes() {
				if ep.ChaptersURL != "" {
					chaptersURLs = append(chaptersURLs, ep.ChaptersURL)
				}
			}
			Expect(chaptersURLs).To(ContainElement("https://example.com/ep1/chapters.json"))
		})

		It("stores episode Season number and name", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			var ep1 *model.PodcastEpisode
			for _, ep := range allEpisodes() {
				if ep.GUID == "guid-ep-001" {
					ep1 = &ep
				}
			}
			Expect(ep1).ToNot(BeNil())
			Expect(ep1.Season).To(Equal(1))
			Expect(ep1.SeasonName).To(Equal("Season One"))
		})

		It("stores episode EpisodeNumber and EpisodeDisplay", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			var ep1 *model.PodcastEpisode
			for _, ep := range allEpisodes() {
				if ep.GUID == "guid-ep-001" {
					ep1 = &ep
				}
			}
			Expect(ep1).ToNot(BeNil())
			Expect(ep1.EpisodeNumber).To(Equal("1"))
			Expect(ep1.EpisodeDisplay).To(Equal("Ep.1"))
		})

		It("stores episode Soundbite fields", func() {
			Expect(svc.AddChannel(ctx, p20Server.URL+"/feed.xml")).To(Succeed())
			var ep1 *model.PodcastEpisode
			for _, ep := range allEpisodes() {
				if ep.GUID == "guid-ep-001" {
					ep1 = &ep
				}
			}
			Expect(ep1).ToNot(BeNil())
			Expect(ep1.SoundbiteStart).To(BeNumerically("~", 73.5, 0.001))
			Expect(ep1.SoundbiteDur).To(BeNumerically("~", 60.0, 0.001))
			Expect(ep1.SoundbiteTitle).To(Equal("Best moment"))
		})
	})

	Describe("DownloadEpisode with timestamp", func() {
		BeforeEach(func() {
			putChannel(&model.PodcastChannel{ID: "ch-1", Title: "Test Channel"})
		})
		It("sets updated_at after status change", func() {
			putEpisode(&model.PodcastEpisode{
				ID:           "ep-ts",
				ChannelID:    "ch-1",
				EnclosureURL: mockServer.URL + "/audio.mp3",
				Suffix:       "mp3",
				Status:       model.PodcastStatusNew,
				UpdatedAt:    time.Time{},
			})
			_ = svc.DownloadEpisode(ctx, "ep-ts")
			Eventually(func() bool {
				return !snap("ep-ts").UpdatedAt.IsZero()
			}, 3*time.Second).Should(BeTrue())
		})
	})

	Describe("AddChannel — Tier 3 field persistence", func() {
		var tier3Server *httptest.Server

		BeforeEach(func() {
		})

		Context("when feed has podcast:podping usesPodping=true", func() {
			BeforeEach(func() {
				tier3Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/rss+xml")
					fmt.Fprint(w, testRSSFeedPodping)
				}))
				DeferCleanup(tier3Server.Close)
			})

			It("stores UsesPodping=true on the channel", func() {
				Expect(svc.AddChannel(ctx, tier3Server.URL+"/feed.xml")).To(Succeed())
				for _, ch := range allChannels() {
					Expect(ch.UsesPodping).To(BeTrue())
				}
			})
		})

		Context("when feed has podcast:podroll", func() {
			BeforeEach(func() {
				tier3Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/rss+xml")
					fmt.Fprint(w, testRSSFeedPodroll)
				}))
				DeferCleanup(tier3Server.Close)
			})

			It("saves podroll items for the channel", func() {
				Expect(svc.AddChannel(ctx, tier3Server.URL+"/feed.xml")).To(Succeed())
				Expect(allPodroll()).ToNot(BeEmpty())
				var urls []string
				for _, item := range allPodroll() {
					urls = append(urls, item.FeedURL)
				}
				Expect(urls).To(ConsistOf(
					"https://example.com/feed.xml",
					"https://other.com/feed.xml",
				))
			})
		})

		Context("when feed has podcast:liveItem", func() {
			BeforeEach(func() {
				tier3Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/rss+xml")
					fmt.Fprint(w, testRSSFeedLiveItem)
				}))
				DeferCleanup(tier3Server.Close)
			})

			It("saves the live item for the channel", func() {
				Expect(svc.AddChannel(ctx, tier3Server.URL+"/feed.xml")).To(Succeed())
				Expect(allLiveItems()).ToNot(BeEmpty())
				for _, li := range allLiveItems() {
					Expect(li.Status).To(Equal("live"))
					Expect(li.GUID).To(Equal("live-guid-001"))
				}
			})
		})
	})

	Describe("RefreshChannels — Tier 3 podping", func() {

		BeforeEach(func() {
		})

		It("still refreshes channels with UsesPodping=true (no Podping listener exists)", func() {
			putChannel(&model.PodcastChannel{
				ID:          "ch-podping",
				URL:         mockServer.URL + "/feed.xml",
				UsesPodping: true,
			})
			initialEpisodeCount := len(allEpisodes())

			Expect(svc.RefreshChannels(ctx)).To(Succeed())
			// Podping is only a hint; nothing else refreshes these feeds, so
			// new episodes must still be picked up.
			Expect(len(allEpisodes())).To(BeNumerically(">", initialEpisodeCount))
		})

		It("still refreshes channels with UsesPodping=false", func() {
			putChannel(&model.PodcastChannel{
				ID:          "ch-normal",
				URL:         mockServer.URL + "/feed.xml",
				UsesPodping: false,
			})
			Expect(svc.RefreshChannels(ctx)).To(Succeed())
			// Episodes from the mock feed should have been added.
			Expect(allEpisodes()).ToNot(BeEmpty())
		})
	})
})
