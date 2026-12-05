package plugins

import (
	"context"
	"os"
	"path/filepath"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// writePluginData stores a file in the plugin's storage folder and returns its path.
func writePluginData(id string) string {
	GinkgoHelper()
	dir := filepath.Join(conf.Server().DataFolder.String(), "plugins", id, "storage")
	Expect(os.MkdirAll(dir, 0700)).To(Succeed())
	path := filepath.Join(dir, "data.txt")
	Expect(os.WriteFile(path, []byte("data"), 0600)).To(Succeed())
	return path
}

var _ = Describe("ResetPluginData", func() {
	var ctx context.Context
	var m *Manager
	var repo model.PluginRepository
	var dataDir string

	BeforeEach(func() {
		ctx = adminContext(GinkgoT().Context())
		dataDir = GinkgoT().TempDir()
		conf.Update(func(c *conf.Options) { c.DataFolder = conf.NewDir(dataDir) })
	})

	Context("with plugins that are not loaded", func() {
		var broker *testBroker

		BeforeEach(func() {
			ds := newTestDataStore(
				model.Plugin{ID: "my-plugin", LeftoverData: true, LastError: "boom", Config: `{"k":"v"}`, AllUsers: true},
				model.Plugin{ID: "other-plugin", LeftoverData: true},
				model.Plugin{ID: "enabled-plugin", Enabled: true},
				model.Plugin{ID: "my-plugin" + PackageExtension, LeftoverData: true},
				model.Plugin{ID: "..", LeftoverData: true},
			)
			repo = ds.Plugin()
			broker = &testBroker{}
			m = &Manager{ds: ds, broker: broker}
		})

		It("deletes only the data of that plugin, keeping its settings", func() {
			writePluginData("my-plugin")
			otherFile := writePluginData("other-plugin")

			Expect(m.ResetPluginData(ctx, "my-plugin")).To(Succeed())

			Expect(filepath.Join(dataDir, "plugins", "my-plugin")).ToNot(BeADirectory())
			Expect(otherFile).To(BeAnExistingFile())
			p, err := repo.Get(ctx, "my-plugin")
			Expect(err).ToNot(HaveOccurred())
			Expect(p.LeftoverData).To(BeFalse())
			Expect(p.LastError).To(BeEmpty())
			Expect(p.Config).To(Equal(`{"k":"v"}`))
			Expect(p.AllUsers).To(BeTrue())
			other, err := repo.Get(ctx, "other-plugin")
			Expect(err).ToNot(HaveOccurred())
			Expect(other.LeftoverData).To(BeTrue())
			Expect(broker.lastEvent.Data(broker.lastEvent)).To(Equal(`{"plugin":["my-plugin"]}`))
		})

		It("succeeds when there is no data", func() {
			Expect(m.ResetPluginData(ctx, "my-plugin")).To(Succeed())

			p, err := repo.Get(ctx, "my-plugin")
			Expect(err).ToNot(HaveOccurred())
			Expect(p.LeftoverData).To(BeFalse())
		})

		It("refuses to reset an enabled plugin", func() {
			dataFile := writePluginData("enabled-plugin")

			Expect(m.ResetPluginData(ctx, "enabled-plugin")).To(MatchError(ErrPluginEnabled))

			Expect(dataFile).To(BeAnExistingFile())
		})

		It("never deletes the package of another plugin", func() {
			pkg := filepath.Join(dataDir, "plugins", "my-plugin"+PackageExtension)
			Expect(os.MkdirAll(filepath.Dir(pkg), 0700)).To(Succeed())
			Expect(os.WriteFile(pkg, []byte("package"), 0600)).To(Succeed())

			Expect(m.ResetPluginData(ctx, "my-plugin"+PackageExtension)).To(Succeed())

			Expect(pkg).To(BeAnExistingFile())
		})

		It("rejects a path-like ID", func() {
			dataFile := writePluginData("my-plugin")

			Expect(m.ResetPluginData(ctx, "..")).To(MatchError(ContainSubstring("invalid plugin ID")))

			Expect(dataFile).To(BeAnExistingFile())
		})

		It("returns not found for an unknown plugin", func() {
			Expect(m.ResetPluginData(ctx, "unknown")).To(MatchError(model.ErrNotFound))
		})
	})

	Context("with a loaded plugin", func() {
		var dbFile string

		BeforeEach(func() {
			m, _ = createTestManagerWithPlugins(nil, "test-kvstore"+PackageExtension)
			repo = m.ds.Plugin()
			dbFile = filepath.Join(dataDir, "plugins", "test-kvstore", "kvstore.db")
			Expect(dbFile).To(BeAnExistingFile())
		})

		It("unloads a plugin that was disabled in the DB but is still running", func() {
			p, err := repo.Get(ctx, "test-kvstore")
			Expect(err).ToNot(HaveOccurred())
			p.Enabled = false
			Expect(repo.Put(ctx, p)).To(Succeed())

			Expect(m.ResetPluginData(ctx, "test-kvstore")).To(Succeed())

			Expect(m.GetPluginInfo()).To(BeEmpty())
			Expect(filepath.Dir(dbFile)).ToNot(BeADirectory())
		})

		It("keeps leftover data, and stops asking about it, when the plugin is enabled", func() {
			Expect(m.DisablePlugin(ctx, "test-kvstore")).To(Succeed())
			dataFile := writePluginData("test-kvstore")
			p, err := repo.Get(ctx, "test-kvstore")
			Expect(err).ToNot(HaveOccurred())
			p.LeftoverData = true
			Expect(repo.Put(ctx, p)).To(Succeed())

			Expect(m.EnablePlugin(ctx, "test-kvstore")).To(Succeed())

			p, err = repo.Get(ctx, "test-kvstore")
			Expect(err).ToNot(HaveOccurred())
			Expect(p.LeftoverData).To(BeFalse())
			Expect(dataFile).To(BeAnExistingFile())
			Expect(dbFile).To(BeAnExistingFile())
		})
	})
})
