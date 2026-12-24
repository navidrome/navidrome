package plugins

import (
	"context"
	"fmt"
	"net/http"
	"sync"

	"github.com/navidrome/navidrome/core/agents"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/server/events"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Manager", Ordered, func() {
	var ctx context.Context

	BeforeAll(func() {
		ctx = GinkgoT().Context()
		newTestDataStore(testManagerPlugins...)
	})

	Describe("Plugin Loading", func() {
		It("loads enabled plugins from DB on Start", func() {
			// Plugin is already loaded by testManager.Start() via loadEnabledPlugins
			names := testManager.PluginNames(string(CapabilityMetadataAgent))
			Expect(names).To(ContainElement("test-metadata-agent"))
		})
	})

	Describe("unloadPlugin", func() {
		It("removes a loaded plugin", func() {
			// Plugin is already loaded from Start
			err := testManager.unloadPlugin(ctx, "test-metadata-agent")
			Expect(err).ToNot(HaveOccurred())

			names := testManager.PluginNames(string(CapabilityMetadataAgent))
			Expect(names).ToNot(ContainElement("test-metadata-agent"))
		})

		It("returns error when plugin not found", func() {
			err := testManager.unloadPlugin(ctx, "nonexistent")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("not found"))
		})
	})

	Describe("EnablePlugin", func() {
		It("enables and loads a disabled plugin", func() {
			// First disable the plugin (which also unloads it)
			err := testManager.DisablePlugin(ctx, "test-metadata-agent")
			Expect(err).ToNot(HaveOccurred())
			Expect(testManager.PluginNames(string(CapabilityMetadataAgent))).ToNot(ContainElement("test-metadata-agent"))

			// Enable it
			err = testManager.EnablePlugin(ctx, "test-metadata-agent")
			Expect(err).ToNot(HaveOccurred())

			names := testManager.PluginNames(string(CapabilityMetadataAgent))
			Expect(names).To(ContainElement("test-metadata-agent"))
		})
	})

	Describe("DisablePlugin", func() {
		It("disables and unloads an enabled plugin", func() {
			// Ensure the plugin is loaded first
			_ = testManager.EnablePlugin(ctx, "test-metadata-agent")

			err := testManager.DisablePlugin(ctx, "test-metadata-agent")
			Expect(err).ToNot(HaveOccurred())

			names := testManager.PluginNames(string(CapabilityMetadataAgent))
			Expect(names).ToNot(ContainElement("test-metadata-agent"))
		})
	})

	Describe("UpdatePluginHosts", func() {
		const id = "test-metadata-agent"
		var repo model.PluginRepository

		BeforeEach(func() {
			newTestDataStore(testManagerPlugins...)
			repo = testManager.ds.Plugin()
			Expect(testManager.UpdatePluginHosts(ctx, id, `[" API.Example.com "]`, true)).To(Succeed())
		})

		It("stores the normalized list and the flag", func() {
			stored, err := repo.Get(adminContext(ctx), id)
			Expect(err).ToNot(HaveOccurred())
			Expect(stored.AllowedHosts).To(Equal(`["api.example.com"]`))
			Expect(stored.RestrictHosts).To(BeTrue())
		})

		It("saves nothing when an entry is invalid", func() {
			err := testManager.UpdatePluginHosts(ctx, id, `["other.com","http://bad"]`, false)
			Expect(err).To(MatchError(model.ErrValidation))

			stored, err := repo.Get(adminContext(ctx), id)
			Expect(err).ToNot(HaveOccurred())
			Expect(stored.AllowedHosts).To(Equal(`["api.example.com"]`))
			Expect(stored.RestrictHosts).To(BeTrue())
		})
	})

	Describe("UpdatePluginSQLiteMaxSize", func() {
		const id = "test-metadata-agent"
		var repo model.PluginRepository

		BeforeEach(func() {
			newTestDataStore(testManagerPlugins...)
			repo = testManager.ds.Plugin()
			Expect(testManager.UpdatePluginSQLiteMaxSize(ctx, id, 1000)).To(Succeed())
		})

		It("stores the size", func() {
			stored, err := repo.Get(adminContext(ctx), id)
			Expect(err).ToNot(HaveOccurred())
			Expect(stored.SQLiteMaxSize).To(BeEquivalentTo(1000))
		})

		It("refuses a negative size and saves nothing", func() {
			Expect(testManager.UpdatePluginSQLiteMaxSize(ctx, id, -1)).To(MatchError(model.ErrValidation))

			stored, err := repo.Get(adminContext(ctx), id)
			Expect(err).ToNot(HaveOccurred())
			Expect(stored.SQLiteMaxSize).To(BeEquivalentTo(1000))
		})
	})

	Describe("GetPluginInfo", func() {
		BeforeEach(func() {
			// Ensure plugin is loaded for this test
			_ = testManager.EnablePlugin(ctx, "test-metadata-agent")
		})

		It("returns information about all loaded plugins", func() {
			info := testManager.GetPluginInfo()
			Expect(info).To(HaveKey("test-metadata-agent"))
			Expect(info["test-metadata-agent"].Name).To(Equal("Test Plugin"))
			Expect(info["test-metadata-agent"].Version).To(Equal("1.0.0"))
		})
	})

	It("can call the plugin concurrently", func() {
		// Ensure plugin is loaded
		_ = testManager.EnablePlugin(ctx, "test-metadata-agent")

		const concurrency = 30
		errs := make(chan error, concurrency)
		bios := make(chan string, concurrency)

		g := sync.WaitGroup{}
		g.Add(concurrency)
		for i := range concurrency {
			go func(i int) {
				defer g.Done()
				a, ok := testManager.LoadMediaAgent("test-metadata-agent")
				Expect(ok).To(BeTrue())
				agent := a.(agents.ArtistBiographyRetriever)
				bio, err := agent.GetArtistBiography(ctx, fmt.Sprintf("artist-%d", i), fmt.Sprintf("Artist %d", i), "")
				if err != nil {
					errs <- err
					return
				}
				bios <- bio
			}(i)
		}
		g.Wait()

		// Collect results
		for range concurrency {
			select {
			case err := <-errs:
				Expect(err).ToNot(HaveOccurred())
			case bio := <-bios:
				Expect(bio).To(ContainSubstring("Biography for Artist"))
			}
		}
	})

	Describe("sendPluginRefreshEvent", func() {
		var broker *testBroker
		var manager *Manager

		BeforeEach(func() {
			broker = &testBroker{}
			manager = &Manager{
				broker: broker,
			}
		})

		It("sends refresh event with multiple plugin IDs", func() {
			manager.sendPluginRefreshEvent(ctx, "plugin-1", "plugin-2", "plugin-3")

			Expect(broker.broadcastCalled).To(BeTrue())
			Expect(broker.lastEventCtx).To(Equal(ctx))
			refreshEvent, ok := broker.lastEvent.(*events.RefreshResource)
			Expect(ok).To(BeTrue())
			Expect(refreshEvent.Data(refreshEvent)).To(Equal(`{"plugin":["plugin-1","plugin-2","plugin-3"]}`))
		})

		It("does not panic when broker is nil", func() {
			manager.broker = nil
			Expect(func() {
				manager.sendPluginRefreshEvent(ctx, "test-plugin")
			}).ToNot(Panic())
		})
	})
})

// testBroker is a simple mock implementation of events.Broker for testing
type testBroker struct {
	lastEvent       events.Event
	lastEventCtx    context.Context
	broadcastCalled bool
}

func (m *testBroker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Not used in tests
}

func (m *testBroker) SendMessage(ctx context.Context, event events.Event) {
	// Not used in tests
}

func (m *testBroker) SendBroadcastMessage(ctx context.Context, event events.Event) {
	m.lastEvent = event
	m.lastEventCtx = ctx
	m.broadcastCalled = true
}
