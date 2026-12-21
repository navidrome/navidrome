package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/plugins"
	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var samplePlugins = model.Plugins{
	{ID: "alpha", Manifest: `{"name":"Alpha","version":"1.0.0","author":"me"}`, Enabled: true},
	{ID: "beta", Manifest: `{"name":"Beta","version":"2.1.0","author":"me"}`, Enabled: false, LastError: "boom"},
}

var _ = Describe("plugin command format flags", func() {
	// Regression: list and info must not share a format variable. Binding the
	// same var on both commands makes the last init() registration clobber the
	// other's default, breaking `plugin list` with no -f flag.
	It("defaults `list -f` to table", func() {
		Expect(pluginListCmd.Flags().Lookup("format").DefValue).To(Equal("table"))
	})

	It("defaults `info -f` to text", func() {
		Expect(pluginInfoCmd.Flags().Lookup("format").DefValue).To(Equal("text"))
	})
})

var _ = Describe("formatPluginList", func() {
	It("renders csv with a header and one row per plugin", func() {
		out, err := formatPluginList(samplePlugins, "csv")
		Expect(err).ToNot(HaveOccurred())
		lines := strings.Split(strings.TrimSpace(out), "\n")
		Expect(lines).To(HaveLen(3)) // header + 2 rows
		Expect(lines[0]).To(ContainSubstring("id"))
		Expect(out).To(ContainSubstring("alpha"))
		Expect(out).To(ContainSubstring("beta"))
	})

	It("renders valid json", func() {
		out, err := formatPluginList(samplePlugins, "json")
		Expect(err).ToNot(HaveOccurred())
		var got []map[string]any
		Expect(json.Unmarshal([]byte(out), &got)).To(Succeed())
		Expect(got).To(HaveLen(2))
	})

	It("renders a human table by default", func() {
		out, err := formatPluginList(samplePlugins, "table")
		Expect(err).ToNot(HaveOccurred())
		Expect(out).To(ContainSubstring("Alpha"))
		Expect(out).To(ContainSubstring("1.0.0"))
	})

	It("errors on an unknown format", func() {
		_, err := formatPluginList(samplePlugins, "yaml")
		Expect(err).To(HaveOccurred())
	})
})

// parseEditFlags parses args as `plugin edit` does, then restores the flags for the next spec.
func parseEditFlags(ctx context.Context, args ...string) pluginEditOptions {
	GinkgoHelper()
	DeferCleanup(func() {
		for _, name := range []string{"allowed-hosts", "restrict-hosts", "sqlite-max-size", "config", "users", "all-users"} {
			f := pluginEditCmd.Flags().Lookup(name)
			Expect(f.Value.Set(f.DefValue)).To(Succeed())
			f.Changed = false
		}
	})
	Expect(pluginEditCmd.ParseFlags(args)).To(Succeed())
	return buildEditOptionsFromFlags(ctx, pluginEditCmd)
}

var _ = Describe("applyPluginEdit", func() {
	var cur *model.Plugin
	var ctx context.Context
	var ds model.DataStore
	BeforeEach(func() {
		ctx = GinkgoT().Context()
		ds = persistence.New(db.Db())
		for _, name := range []string{"alice", "bob"} {
			Expect(ds.User().Put(ctx, &model.User{ID: name + "-id", UserName: name, NewPassword: "pw"})).To(Succeed())
		}
		cur = &model.Plugin{ID: "alpha", Users: `["bob"]`, Libraries: `[1,2]`, AllowWriteAccess: true}
	})

	It("validates then updates config when config is provided", func() {
		mgr := &tests.MockPluginManager{}
		cfg := `{"key":"val"}`
		err := applyPluginEdit(ctx, ds, mgr, cur, pluginEditOptions{config: &cfg})
		Expect(err).ToNot(HaveOccurred())
		Expect(mgr.ValidatePluginConfigCalls).To(HaveLen(1))
		Expect(mgr.ValidatePluginConfigCalls[0].ConfigJSON).To(Equal(cfg))
		Expect(mgr.UpdatePluginConfigCalls).To(HaveLen(1))
		Expect(mgr.UpdatePluginConfigCalls[0].ConfigJSON).To(Equal(cfg))
	})

	It("updates libraries with allLibraries and write access", func() {
		mgr := &tests.MockPluginManager{}
		all := true
		wr := true
		err := applyPluginEdit(ctx, ds, mgr, cur,
			pluginEditOptions{allLibraries: &all, writeAccess: &wr})
		Expect(err).ToNot(HaveOccurred())
		Expect(mgr.UpdatePluginLibrariesCalls).To(HaveLen(1))
		Expect(mgr.UpdatePluginLibrariesCalls[0].AllLibraries).To(BeTrue())
		Expect(mgr.UpdatePluginLibrariesCalls[0].AllowWriteAccess).To(BeTrue())
	})

	It("preserves existing fields when only the write-access flag changes", func() {
		mgr := &tests.MockPluginManager{}
		no := false
		err := applyPluginEdit(ctx, ds, mgr, cur, pluginEditOptions{writeAccess: &no})
		Expect(err).ToNot(HaveOccurred())
		Expect(mgr.UpdatePluginLibrariesCalls).To(HaveLen(1))
		Expect(mgr.UpdatePluginLibrariesCalls[0].LibrariesJSON).To(Equal(`[1,2]`)) // not wiped
		Expect(mgr.UpdatePluginLibrariesCalls[0].AllowWriteAccess).To(BeFalse())
	})

	It("sets allUsers, preserving existing users, when only the all-users flag changes", func() {
		mgr := &tests.MockPluginManager{}
		all := true
		err := applyPluginEdit(ctx, ds, mgr, cur, pluginEditOptions{allUsers: &all})
		Expect(err).ToNot(HaveOccurred())
		Expect(mgr.UpdatePluginUsersCalls).To(HaveLen(1))
		Expect(mgr.UpdatePluginUsersCalls[0].AllUsers).To(BeTrue())
		Expect(mgr.UpdatePluginUsersCalls[0].UsersJSON).To(Equal(`["bob"]`)) // not wiped
	})

	It("preserves the other login setting when only one changes", func() {
		mgr := &tests.MockPluginManager{}
		cur.LinkByUsername = true
		create := true
		Expect(applyPluginEdit(ctx, ds, mgr, cur, pluginEditOptions{createUsers: &create})).To(Succeed())
		Expect(mgr.UpdatePluginAuthCalls).To(HaveLen(1))
		Expect(mgr.UpdatePluginAuthCalls[0].LinkByUsername).To(BeTrue())
		Expect(mgr.UpdatePluginAuthCalls[0].CreateUsers).To(BeTrue())
	})

	DescribeTable("updates the allowed hosts",
		func(args []string, before bool, hosts string, after bool) {
			mgr := &tests.MockPluginManager{}
			cur.AllowedHosts, cur.RestrictHosts = `["stored.com"]`, before
			Expect(applyPluginEdit(ctx, ds, mgr, cur, parseEditFlags(ctx, args...))).To(Succeed())
			Expect(mgr.UpdatePluginHostsCalls).To(HaveLen(1))
			Expect(mgr.UpdatePluginHostsCalls[0].HostsJSON).To(Equal(hosts))
			Expect(mgr.UpdatePluginHostsCalls[0].Restrict).To(Equal(after))
		},
		Entry("a comma list turns the restriction on", []string{"--allowed-hosts", "a.com, 10.0.0.0/8"}, false, `["a.com","10.0.0.0/8"]`, true),
		Entry("a JSON array turns the restriction on", []string{"--allowed-hosts", `["a.com"]`}, false, `["a.com"]`, true),
		Entry("an empty list turns the restriction on", []string{"--allowed-hosts="}, false, `[]`, true),
		Entry("a list of only commas is an empty list", []string{"--allowed-hosts", ", ,"}, false, `[]`, true),
		Entry("a list with the restriction off", []string{"--allowed-hosts", "a.com", "--restrict-hosts=false"}, false, `["a.com"]`, false),
		Entry("the flag alone keeps the list", []string{"--restrict-hosts"}, false, `["stored.com"]`, true),
		Entry("the flag turned off keeps the list", []string{"--restrict-hosts=false"}, true, `["stored.com"]`, false),
	)

	DescribeTable("updates the SQLite max size",
		func(value string, expected int64) {
			mgr := &tests.MockPluginManager{}
			Expect(applyPluginEdit(ctx, ds, mgr, cur, parseEditFlags(ctx, "--sqlite-max-size", value))).To(Succeed())
			Expect(mgr.UpdatePluginSQLiteMaxSizeCalls).To(HaveLen(1))
			Expect(mgr.UpdatePluginSQLiteMaxSizeCalls[0].MaxSize).To(Equal(expected))
		},
		Entry("a size with a unit", "1MB", int64(1000*1000)),
		Entry("an empty value removes the cap", "", int64(0)),
	)

	It("updates nothing when the SQLite max size is invalid", func() {
		mgr := &tests.MockPluginManager{}
		err := applyPluginEdit(ctx, ds, mgr, cur, parseEditFlags(ctx, "--sqlite-max-size", "lots", "--allowed-hosts", "a.com", "--config", "{}"))
		Expect(err).To(MatchError(ContainSubstring(`--sqlite-max-size: invalid size "lots"`)))
		Expect(mgr.UpdatePluginSQLiteMaxSizeCalls).To(BeEmpty())
		Expect(mgr.UpdatePluginHostsCalls).To(BeEmpty())
		Expect(mgr.UpdatePluginConfigCalls).To(BeEmpty())
	})

	It("updates nothing else when an allowed host is invalid", func() {
		mgr := &tests.MockPluginManager{HostsError: model.ErrValidation}
		err := applyPluginEdit(ctx, ds, mgr, cur, parseEditFlags(ctx, "--allowed-hosts", "*", "--config", "{}", "--all-users"))
		Expect(err).To(MatchError(model.ErrValidation))
		Expect(mgr.UpdatePluginConfigCalls).To(BeEmpty())
		Expect(mgr.UpdatePluginUsersCalls).To(BeEmpty())
	})

	DescribeTable("stores the IDs of the --users entries",
		func(value, stored string) {
			mgr := &tests.MockPluginManager{}
			Expect(applyPluginEdit(ctx, ds, mgr, cur, pluginEditOptions{users: &value})).To(Succeed())
			Expect(mgr.UpdatePluginUsersCalls[0].UsersJSON).To(Equal(stored))
		},
		Entry("a comma list of usernames", "alice, bob", `["alice-id","bob-id"]`),
		Entry("a JSON array of usernames", `["alice","bob"]`, `["alice-id","bob-id"]`),
		Entry("a user ID", `["bob-id"]`, `["bob-id"]`),
		Entry("an empty value", "", `[]`),
	)

	It("updates nothing when a --users entry is not a user", func() {
		mgr := &tests.MockPluginManager{}
		err := applyPluginEdit(ctx, ds, mgr, cur, parseEditFlags(ctx, "--users", "alice,carol", "--allowed-hosts", "a.com", "--config", "{}"))
		Expect(err).To(MatchError(ContainSubstring("carol")))
		Expect(mgr.UpdatePluginHostsCalls).To(BeEmpty())
		Expect(mgr.UpdatePluginConfigCalls).To(BeEmpty())
		Expect(mgr.UpdatePluginUsersCalls).To(BeEmpty())
	})

	It("rejects a malformed JSON-array users value", func() {
		mgr := &tests.MockPluginManager{}
		users := `["alice"`
		err := applyPluginEdit(ctx, ds, mgr, cur, pluginEditOptions{users: &users})
		Expect(err).To(MatchError(ContainSubstring("invalid JSON in --users")))
		Expect(mgr.UpdatePluginUsersCalls).To(BeEmpty())
	})

	It("parses a comma-separated libraries value into a JSON array of ints", func() {
		mgr := &tests.MockPluginManager{}
		libs := "1, 2"
		err := applyPluginEdit(ctx, ds, mgr, cur, pluginEditOptions{libraries: &libs})
		Expect(err).ToNot(HaveOccurred())
		Expect(mgr.UpdatePluginLibrariesCalls[0].LibrariesJSON).To(Equal(`[1,2]`))
	})

	It("rejects a non-integer library ID", func() {
		mgr := &tests.MockPluginManager{}
		libs := "1,abc"
		err := applyPluginEdit(ctx, ds, mgr, cur, pluginEditOptions{libraries: &libs})
		Expect(err).To(HaveOccurred())
		Expect(mgr.UpdatePluginLibrariesCalls).To(BeEmpty())
	})

	It("clears allUsers when an explicit users list is set", func() {
		mgr := &tests.MockPluginManager{}
		cur.AllUsers = true
		users := "alice"
		err := applyPluginEdit(ctx, ds, mgr, cur, pluginEditOptions{users: &users})
		Expect(err).ToNot(HaveOccurred())
		Expect(mgr.UpdatePluginUsersCalls[0].AllUsers).To(BeFalse())
	})

	It("clears allLibraries when an explicit libraries list is set", func() {
		mgr := &tests.MockPluginManager{}
		cur.AllLibraries = true
		libs := "1"
		err := applyPluginEdit(ctx, ds, mgr, cur, pluginEditOptions{libraries: &libs})
		Expect(err).ToNot(HaveOccurred())
		Expect(mgr.UpdatePluginLibrariesCalls[0].LibrariesJSON).To(Equal(`[1]`))
		Expect(mgr.UpdatePluginLibrariesCalls[0].AllLibraries).To(BeFalse())
	})

	It("does nothing and errors when no fields are set", func() {
		mgr := &tests.MockPluginManager{}
		err := applyPluginEdit(ctx, ds, mgr, cur, pluginEditOptions{})
		Expect(err).To(HaveOccurred())
	})

	It("aborts the config update when validation fails", func() {
		mgr := &tests.MockPluginManager{ValidateError: errors.New("bad config")}
		cfg := `{"key":"val"}`
		err := applyPluginEdit(ctx, ds, mgr, cur, pluginEditOptions{config: &cfg})
		Expect(err).To(HaveOccurred())
		Expect(mgr.ValidatePluginConfigCalls).To(HaveLen(1))
		Expect(mgr.UpdatePluginConfigCalls).To(BeEmpty())
	})
})

var _ = Describe("isPackagePath", func() {
	It("is true for any .ndp path", func() {
		Expect(isPackagePath("/some/dir/x.ndp")).To(BeTrue())
	})
	It("is false for a bare plugin id", func() {
		Expect(isPackagePath("my-plugin")).To(BeFalse())
	})
})

var _ = Describe("formatPluginInfo", func() {
	It("renders json", func() {
		p := &model.Plugin{ID: "alpha", Manifest: `{}`}
		out, err := formatPluginInfo(p, "json")
		Expect(err).ToNot(HaveOccurred())
		Expect(out).To(ContainSubstring("alpha"))
	})
})

var _ = Describe("formatManifestInfo", func() {
	It("renders text with name, version, author", func() {
		m := &plugins.Manifest{Name: "My Plugin", Version: "2.0.0", Author: "me"}
		out, err := formatManifestInfo(m, "abc123", "text")
		Expect(err).ToNot(HaveOccurred())
		Expect(out).To(ContainSubstring("My Plugin"))
		Expect(out).To(ContainSubstring("2.0.0"))
		Expect(out).To(ContainSubstring("me"))
	})

	It("omits Description and Website when nil", func() {
		m := &plugins.Manifest{Name: "X", Version: "1.0.0", Author: "a"}
		out, err := formatManifestInfo(m, "abc123", "text")
		Expect(err).ToNot(HaveOccurred())
		Expect(out).ToNot(ContainSubstring("Description:"))
		Expect(out).ToNot(ContainSubstring("Website:"))
	})

	It("includes Description and Website when set", func() {
		desc := "a cool plugin"
		site := "https://example.com"
		m := &plugins.Manifest{Name: "X", Version: "1.0.0", Author: "a", Description: &desc, Website: &site}
		out, err := formatManifestInfo(m, "abc123", "text")
		Expect(err).ToNot(HaveOccurred())
		Expect(out).To(ContainSubstring("a cool plugin"))
		Expect(out).To(ContainSubstring("https://example.com"))
	})

	It("renders valid json", func() {
		m := &plugins.Manifest{Name: "X", Version: "1.0.0", Author: "a"}
		out, err := formatManifestInfo(m, "abc123", "json")
		Expect(err).ToNot(HaveOccurred())
		Expect(out).To(ContainSubstring("\"name\""))
	})
})

var _ = Describe("formatPluginInfo enriched text", func() {
	var fixedTime time.Time

	BeforeEach(func() {
		fixedTime = time.Date(2025, 1, 15, 12, 0, 0, 0, time.UTC)
	})

	It("includes Users, Libraries, Allowed hosts, SQLite limit, Permissions, Created, Updated in text output", func() {
		p := &model.Plugin{
			ID:            "myplugin",
			Manifest:      `{"name":"My Plugin","version":"1.0.0","author":"me","permissions":{"users":{},"subsonicapi":{}}}`,
			Enabled:       true,
			Users:         "alice,bob",
			Libraries:     "1,2",
			AllowedHosts:  `["example.com"]`,
			RestrictHosts: true,
			SQLiteMaxSize: 1000 * 1000,
			CreatedAt:     fixedTime,
			UpdatedAt:     fixedTime.Add(time.Hour),
		}
		out, err := formatPluginInfo(p, "text")
		Expect(err).ToNot(HaveOccurred())
		Expect(out).To(ContainSubstring("alice,bob"))
		Expect(out).To(ContainSubstring("1,2"))
		Expect(out).To(MatchRegexp(`Limit hosts: +true`))
		Expect(out).To(MatchRegexp(`SQLite limit: +1\.0 MB`))
		Expect(out).To(ContainSubstring(`["example.com"]`))
		Expect(out).To(ContainSubstring("subsonicapi"))
		Expect(out).To(ContainSubstring("users"))
		Expect(out).To(ContainSubstring("2025-01-15T12:00:00Z"))
	})

	It("omits Users and Libraries lines when empty", func() {
		p := &model.Plugin{
			ID:        "myplugin",
			Manifest:  `{"name":"X","version":"1.0.0","author":"me"}`,
			CreatedAt: fixedTime,
			UpdatedAt: fixedTime,
		}
		out, err := formatPluginInfo(p, "text")
		Expect(err).ToNot(HaveOccurred())
		Expect(out).ToNot(ContainSubstring("Users:"))
		Expect(out).ToNot(ContainSubstring("Libraries:"))
	})
})

var _ = Describe("formatManifestInfo enriched text", func() {
	It("includes Permissions when declared", func() {
		p := &plugins.Permissions{Http: &plugins.HTTPPermission{}}
		m := &plugins.Manifest{Name: "P", Version: "1.0.0", Author: "a", Permissions: p}
		out, err := formatManifestInfo(m, "abc123", "text")
		Expect(err).ToNot(HaveOccurred())
		Expect(out).To(ContainSubstring("http"))
		Expect(out).To(ContainSubstring("Permissions:"))
	})

	It("omits Permissions line when no permissions declared", func() {
		m := &plugins.Manifest{Name: "P", Version: "1.0.0", Author: "a"}
		out, err := formatManifestInfo(m, "abc123", "text")
		Expect(err).ToNot(HaveOccurred())
		Expect(out).ToNot(ContainSubstring("Permissions:"))
	})
})
