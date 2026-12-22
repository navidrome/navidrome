package cmd

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dustin/go-humanize"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/plugins"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/number"
	"github.com/spf13/cobra"
)

// pluginManager is the subset of *plugins.Manager the CLI needs.
type pluginManager interface {
	EnablePlugin(ctx context.Context, id string) error
	DisablePlugin(ctx context.Context, id string) error
	ValidatePluginConfig(ctx context.Context, id, configJSON string) error
	UpdatePluginConfig(ctx context.Context, id, configJSON string) error
	UpdatePluginUsers(ctx context.Context, id, usersJSON string, allUsers bool) error
	UpdatePluginLibraries(ctx context.Context, id, librariesJSON string, allLibraries, allowWriteAccess bool) error
	UpdatePluginAuth(ctx context.Context, id string, linkByUsername, createUsers bool) error
	UpdatePluginHosts(ctx context.Context, id, hostsJSON string, restrict bool) error
	UpdatePluginSQLiteMaxSize(ctx context.Context, id string, maxSize int64) error
	RescanPlugins(ctx context.Context) error
}

var (
	pluginListFormat string
	pluginInfoFormat string
)

var (
	editConfig      string
	editConfigFile  string
	editUsers       string
	editAllUsers    bool
	editLibraries   string
	editAllLibs     bool
	editWriteAccess bool
	editNoWrite     bool
	editLinkByUser  bool
	editCreateUsers bool
	editHosts       string
	editLimitHosts  bool
	editSQLiteSize  string
)

func init() {
	rootCmd.AddCommand(pluginRoot)

	pluginListCmd.Flags().StringVarP(&pluginListFormat, "format", "f", "table", "output format [supported values: table, csv, json]")
	pluginRoot.AddCommand(pluginListCmd)
	pluginRoot.AddCommand(pluginEnableCmd)
	pluginRoot.AddCommand(pluginDisableCmd)

	pluginEditCmd.Flags().StringVar(&editConfig, "config", "", "plugin config as JSON")
	pluginEditCmd.Flags().StringVar(&editConfigFile, "config-file", "", "read plugin config JSON from a file ('-' for stdin)")
	pluginEditCmd.MarkFlagsMutuallyExclusive("config", "config-file")
	pluginEditCmd.Flags().StringVar(&editUsers, "users", "", `usernames or user IDs the plugin may access: comma-separated (alice,bob) or a JSON array (["alice","bob"])`)
	pluginEditCmd.Flags().BoolVar(&editAllUsers, "all-users", false, "grant the plugin access to all users")
	pluginEditCmd.MarkFlagsMutuallyExclusive("users", "all-users")
	pluginEditCmd.Flags().StringVar(&editLibraries, "libraries", "", `library IDs the plugin may access: comma-separated (1,2) or a JSON array ([1,2])`)
	pluginEditCmd.Flags().BoolVar(&editAllLibs, "all-libraries", false, "grant the plugin access to all libraries")
	pluginEditCmd.MarkFlagsMutuallyExclusive("libraries", "all-libraries")
	pluginEditCmd.Flags().BoolVar(&editWriteAccess, "write-access", false, "allow the plugin write access to libraries")
	pluginEditCmd.Flags().BoolVar(&editNoWrite, "no-write-access", false, "deny the plugin write access to libraries")
	pluginEditCmd.MarkFlagsMutuallyExclusive("write-access", "no-write-access")
	pluginEditCmd.Flags().BoolVar(&editLinkByUser, "link-by-username", false, "let the plugin's logins link to the existing user with the same username")
	pluginEditCmd.Flags().BoolVar(&editCreateUsers, "create-users", false, "let the plugin's logins create users (needs --all-users)")
	pluginEditCmd.Flags().StringVar(&editHosts, "allowed-hosts", "", `limit the plugin to these hosts: comma-separated (example.com,10.0.0.0/8) or a JSON array; empty blocks all network access`)
	pluginEditCmd.Flags().BoolVar(&editLimitHosts, "restrict-hosts", false, "limit the plugin to the stored allowed hosts (=false removes the limit and keeps the list)")
	pluginEditCmd.Flags().StringVar(&editSQLiteSize, "sqlite-max-size", "", `set the size of the plugin's SQLite database, instead of the size its manifest asks for (10MB, 2GB); empty goes back to the manifest size`)
	pluginRoot.AddCommand(pluginEditCmd)

	pluginInfoCmd.Flags().StringVarP(&pluginInfoFormat, "format", "f", "text", "output format [supported values: text, json]")
	pluginRoot.AddCommand(pluginInfoCmd)
	pluginRoot.AddCommand(pluginValidateCmd)
	pluginRoot.AddCommand(pluginRescanCmd)
}

var (
	pluginRoot = &cobra.Command{
		Use:   "plugin",
		Short: "Manage and inspect plugins",
		Long:  "List, inspect, enable, disable, configure, rescan, and validate plugins",
	}

	pluginListCmd = &cobra.Command{
		Use:   "list",
		Short: "List installed plugins",
		Run: func(cmd *cobra.Command, args []string) {
			runPluginList(cmd.Context())
		},
	}

	pluginEnableCmd = &cobra.Command{
		Use:   "enable <id>",
		Short: "Enable a plugin",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			requirePluginsEnabled(cmd.Context())
			_, ctx := getAdminContext(cmd.Context())
			mgr := GetPluginManager(ctx)
			if err := enablePlugin(ctx, mgr, args[0]); err != nil {
				log.FatalContext(ctx, "Failed to enable plugin", "id", args[0], "error", err)
			}
		},
	}

	pluginDisableCmd = &cobra.Command{
		Use:   "disable <id>",
		Short: "Disable a plugin",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			requirePluginsEnabled(cmd.Context())
			_, ctx := getAdminContext(cmd.Context())
			mgr := GetPluginManager(ctx)
			if err := disablePlugin(ctx, mgr, args[0]); err != nil {
				log.FatalContext(ctx, "Failed to disable plugin", "id", args[0], "error", err)
			}
		},
	}
)

var (
	pluginInfoCmd = &cobra.Command{
		Use:   "info <id|file.ndp>",
		Short: "Show details for an installed plugin or a .ndp package",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			runPluginInfo(cmd.Context(), args[0])
		},
	}

	pluginValidateCmd = &cobra.Command{
		Use:   "validate <id|file.ndp>",
		Short: "Validate an installed plugin or a .ndp package manifest",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			runPluginValidate(cmd.Context(), args[0])
		},
	}
)

// isPackagePath checks only the extension (not existence) so a mistyped path
// still routes to ReadManifest, which reports a precise "no such file" error.
func isPackagePath(arg string) bool {
	return strings.HasSuffix(arg, plugins.PackageExtension)
}

func formatPluginInfo(p *model.Plugin, format string) (string, error) {
	switch format {
	case "json":
		b, err := json.MarshalIndent(p, "", "  ")
		if err != nil {
			return "", err
		}
		return string(b), nil
	case "text":
	default:
		return "", fmt.Errorf("invalid output format %q (supported: text, json)", format)
	}
	name, version := manifestSummary(*p)
	var sb strings.Builder
	fmt.Fprintf(&sb, "ID:           %s\n", p.ID)
	fmt.Fprintf(&sb, "Name:         %s\n", name)
	fmt.Fprintf(&sb, "Version:      %s\n", version)
	fmt.Fprintf(&sb, "Enabled:      %t\n", p.Enabled)
	fmt.Fprintf(&sb, "Path:         %s\n", p.Path)
	fmt.Fprintf(&sb, "SHA256:       %s\n", p.SHA256)
	fmt.Fprintf(&sb, "All users:    %t\n", p.AllUsers)
	fmt.Fprintf(&sb, "All libs:     %t\n", p.AllLibraries)
	fmt.Fprintf(&sb, "Write access: %t\n", p.AllowWriteAccess)
	fmt.Fprintf(&sb, "Link users:   %t\n", p.LinkByUsername)
	fmt.Fprintf(&sb, "Create users: %t\n", p.CreateUsers)
	fmt.Fprintf(&sb, "Limit hosts:  %t\n", p.RestrictHosts)
	if p.AllowedHosts != "" {
		fmt.Fprintf(&sb, "Hosts:        %s\n", p.AllowedHosts)
	}
	if p.SQLiteMaxSize > 0 {
		fmt.Fprintf(&sb, "SQLite limit: %s\n", humanize.Bytes(uint64(p.SQLiteMaxSize)))
	}
	if p.Users != "" {
		fmt.Fprintf(&sb, "Users:        %s\n", p.Users)
	}
	if p.Libraries != "" {
		fmt.Fprintf(&sb, "Libraries:    %s\n", p.Libraries)
	}
	if m, err := plugins.ParseManifest([]byte(p.Manifest)); err == nil {
		if perms := m.Permissions.DeclaredNames(); len(perms) > 0 {
			fmt.Fprintf(&sb, "Permissions:  %s\n", strings.Join(perms, ", "))
		}
	}
	if !p.CreatedAt.IsZero() {
		fmt.Fprintf(&sb, "Created:      %s\n", p.CreatedAt.Format(time.RFC3339))
	}
	if !p.UpdatedAt.IsZero() {
		fmt.Fprintf(&sb, "Updated:      %s\n", p.UpdatedAt.Format(time.RFC3339))
	}
	if p.Config != "" {
		fmt.Fprintf(&sb, "Config:       %s\n", p.Config)
	}
	if p.LastError != "" {
		fmt.Fprintf(&sb, "Last error:   %s\n", p.LastError)
	}
	return sb.String(), nil
}

func formatManifestInfo(m *plugins.Manifest, sha256, format string) (string, error) {
	switch format {
	case "json":
		b, err := json.MarshalIndent(struct {
			*plugins.Manifest
			SHA256 string `json:"sha256"`
		}{m, sha256}, "", "  ")
		if err != nil {
			return "", err
		}
		return string(b), nil
	case "text":
	default:
		return "", fmt.Errorf("invalid output format %q (supported: text, json)", format)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Name:    %s\n", m.Name)
	fmt.Fprintf(&sb, "Version: %s\n", m.Version)
	fmt.Fprintf(&sb, "Author:  %s\n", m.Author)
	if m.Description != nil {
		fmt.Fprintf(&sb, "Description: %s\n", *m.Description)
	}
	if m.Website != nil {
		fmt.Fprintf(&sb, "Website: %s\n", *m.Website)
	}
	if perms := m.Permissions.DeclaredNames(); len(perms) > 0 {
		fmt.Fprintf(&sb, "Permissions: %s\n", strings.Join(perms, ", "))
	}
	fmt.Fprintf(&sb, "SHA256:  %s\n", sha256)
	return sb.String(), nil
}

func runPluginInfo(ctx context.Context, arg string) {
	if isPackagePath(arg) {
		m, err := plugins.ReadManifest(arg)
		if err != nil {
			log.FatalContext(ctx, "Failed to read package", "path", arg, "error", err)
		}
		sha, err := plugins.ComputeFileSHA256(arg)
		if err != nil {
			log.FatalContext(ctx, "Failed to hash package", "path", arg, "error", err)
		}
		out, err := formatManifestInfo(m, sha, pluginInfoFormat)
		if err != nil {
			log.FatalContext(ctx, "Failed to format output", "error", err)
		}
		fmt.Print(out)
		return
	}
	requirePluginsEnabled(ctx)
	ds, ctx := getAdminContext(ctx)
	p, err := ds.Plugin().Get(ctx, arg)
	if err != nil {
		log.FatalContext(ctx, "Plugin not found", "id", arg, "error", err)
	}
	out, err := formatPluginInfo(p, pluginInfoFormat)
	if err != nil {
		log.FatalContext(ctx, "Failed to format output", "error", err)
	}
	fmt.Print(out)
}

func runPluginValidate(ctx context.Context, arg string) {
	if isPackagePath(arg) {
		if _, err := plugins.ReadManifest(arg); err != nil {
			log.FatalContext(ctx, "Validation failed", "path", arg, "error", err)
		}
		fmt.Printf("%s: OK\n", arg)
		return
	}
	requirePluginsEnabled(ctx)
	ds, ctx := getAdminContext(ctx)
	p, err := ds.Plugin().Get(ctx, arg)
	if err != nil {
		log.FatalContext(ctx, "Plugin not found", "id", arg, "error", err)
	}
	if _, err := plugins.ParseManifest([]byte(p.Manifest)); err != nil {
		log.FatalContext(ctx, "Validation failed", "id", arg, "error", err)
	}
	if p.Config != "" {
		mgr := GetPluginManager(ctx)
		if err := mgr.ValidatePluginConfig(ctx, arg, p.Config); err != nil {
			log.FatalContext(ctx, "Config validation failed", "id", arg, "error", err)
		}
	}
	fmt.Printf("%s: OK\n", arg)
}

// manifestSummary extracts the display name and version from a stored manifest JSON, falling
// back to the plugin ID when the manifest can't be parsed.
func manifestSummary(p model.Plugin) (name, version string) {
	var m struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(p.Manifest), &m); err != nil {
		return p.ID, ""
	}
	return m.Name, m.Version
}

func formatPluginList(list model.Plugins, format string) (string, error) {
	switch format {
	case "json":
		b, err := json.MarshalIndent(list, "", "  ")
		if err != nil {
			return "", err
		}
		return string(b), nil
	case "csv":
		var sb strings.Builder
		w := csv.NewWriter(&sb)
		_ = w.Write([]string{"id", "name", "version", "enabled", "last error"})
		for _, p := range list {
			name, version := manifestSummary(p)
			_ = w.Write([]string{p.ID, name, version, strconv.FormatBool(p.Enabled), p.LastError})
		}
		w.Flush()
		return sb.String(), w.Error()
	case "table":
		var sb strings.Builder
		w := newTabWriter(&sb)
		fmt.Fprintln(w, "ID\tNAME\tVERSION\tENABLED\tLAST ERROR")
		for _, p := range list {
			name, version := manifestSummary(p)
			fmt.Fprintf(w, "%s\t%s\t%s\t%t\t%s\n", p.ID, name, version, p.Enabled, p.LastError)
		}
		w.Flush()
		return sb.String(), nil
	default:
		return "", fmt.Errorf("invalid output format %q (supported: table, csv, json)", format)
	}
}

func runPluginList(ctx context.Context) {
	requirePluginsEnabled(ctx)
	ds, ctx := getAdminContext(ctx)
	list, err := ds.Plugin().GetAll(ctx)
	if err != nil {
		log.FatalContext(ctx, "Failed to list plugins", "error", err)
	}
	out, err := formatPluginList(list, pluginListFormat)
	if err != nil {
		log.FatalContext(ctx, "Failed to format output", "error", err)
	}
	fmt.Print(out)
}

// requirePluginsEnabled gates DB/manager-backed commands; off-disk .ndp
// inspection deliberately skips this so it works without a configured server.
func requirePluginsEnabled(ctx context.Context) {
	if !conf.Server().Plugins.Enabled {
		log.FatalContext(ctx, "Plugin system is disabled (set Plugins.Enabled to use this command)")
	}
}

func enablePlugin(ctx context.Context, mgr pluginManager, id string) error {
	return mgr.EnablePlugin(ctx, id)
}

func disablePlugin(ctx context.Context, mgr pluginManager, id string) error {
	return mgr.DisablePlugin(ctx, id)
}

type pluginEditOptions struct {
	config         *string // nil = leave unchanged
	users          *string
	allUsers       *bool
	libraries      *string
	allLibraries   *bool
	writeAccess    *bool
	linkByUsername *bool
	createUsers    *bool
	allowedHosts   *string
	restrictHosts  *bool
	sqliteMaxSize  *string
}

var pluginEditCmd = &cobra.Command{
	Use:   "edit <id>",
	Short: "Update a plugin's config and/or permissions",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		requirePluginsEnabled(cmd.Context())
		ds, ctx := getAdminContext(cmd.Context())
		cur, err := ds.Plugin().Get(ctx, args[0])
		if err != nil {
			log.FatalContext(ctx, "Plugin not found", "id", args[0], "error", err)
		}
		mgr := GetPluginManager(ctx)
		opts := buildEditOptionsFromFlags(ctx, cmd)
		if err := applyPluginEdit(ctx, ds, mgr, cur, opts); err != nil {
			log.FatalContext(ctx, "Failed to edit plugin", "id", args[0], "error", err)
		}
	},
}

func buildEditOptionsFromFlags(ctx context.Context, cmd *cobra.Command) pluginEditOptions {
	var opts pluginEditOptions
	switch {
	case cmd.Flags().Changed("config"):
		c := editConfig
		opts.config = &c
	case cmd.Flags().Changed("config-file"):
		c := readConfigFile(ctx, editConfigFile)
		opts.config = &c
	}
	if cmd.Flags().Changed("users") {
		u := editUsers
		opts.users = &u
	}
	if cmd.Flags().Changed("all-users") {
		v := editAllUsers
		opts.allUsers = &v
	}
	if cmd.Flags().Changed("libraries") {
		l := editLibraries
		opts.libraries = &l
	}
	if cmd.Flags().Changed("all-libraries") {
		v := editAllLibs
		opts.allLibraries = &v
	}
	if cmd.Flags().Changed("write-access") || cmd.Flags().Changed("no-write-access") {
		// write-access is part of the library-permission group, so it is updated
		// alongside the (preserved) library list rather than on its own.
		wa := editWriteAccess && !editNoWrite
		opts.writeAccess = &wa
	}
	if cmd.Flags().Changed("link-by-username") {
		opts.linkByUsername = &editLinkByUser
	}
	if cmd.Flags().Changed("create-users") {
		opts.createUsers = &editCreateUsers
	}
	if cmd.Flags().Changed("allowed-hosts") {
		opts.allowedHosts = &editHosts
	}
	if cmd.Flags().Changed("restrict-hosts") {
		opts.restrictHosts = &editLimitHosts
	}
	if cmd.Flags().Changed("sqlite-max-size") {
		opts.sqliteMaxSize = &editSQLiteSize
	}
	return opts
}

func readConfigFile(ctx context.Context, path string) string {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		log.FatalContext(ctx, "Failed to read config file", "path", path, "error", err)
	}
	return string(data)
}

// applyPluginEdit applies the requested changes on top of the plugin's current
// state. Like the native API, it reads the existing users/libraries before
// updating so that flipping one flag (e.g. --write-access) does not wipe
// unspecified fields.
func applyPluginEdit(ctx context.Context, ds model.DataStore, mgr pluginManager, cur *model.Plugin, opts pluginEditOptions) error {
	if opts == (pluginEditOptions{}) {
		return errors.New("nothing to update: provide at least one of --config/--users/--libraries/--write-access/--link-by-username/--create-users/--allowed-hosts/--restrict-hosts/--sqlite-max-size")
	}
	id := cur.ID
	// Users resolve and the size is checked first, so an invalid entry saves nothing from the command
	users := cur.Users
	if opts.users != nil {
		resolved, err := userIDsToJSON(ctx, ds, *opts.users)
		if err != nil {
			return err
		}
		users = resolved
	}
	if err := applyValidatedEdits(ctx, mgr, cur, opts); err != nil {
		return err
	}
	if opts.config != nil {
		if err := mgr.ValidatePluginConfig(ctx, id, *opts.config); err != nil {
			return fmt.Errorf("invalid config: %w", err)
		}
		if err := mgr.UpdatePluginConfig(ctx, id, *opts.config); err != nil {
			return err
		}
	}
	if opts.users != nil || opts.allUsers != nil {
		// an explicit list means "restrict to these users"
		allUsers := gg.Or(opts.allUsers, cur.AllUsers && opts.users == nil)
		if err := mgr.UpdatePluginUsers(ctx, id, users, allUsers); err != nil {
			return err
		}
	}
	if opts.libraries != nil || opts.allLibraries != nil || opts.writeAccess != nil {
		libs, allLibs, writeAccess := cur.Libraries, cur.AllLibraries, cur.AllowWriteAccess
		if opts.libraries != nil {
			parsed, err := librariesToJSON(*opts.libraries)
			if err != nil {
				return err
			}
			libs = parsed
			allLibs = false // an explicit list means "restrict to these libraries"
		}
		if opts.allLibraries != nil {
			allLibs = *opts.allLibraries
		}
		if opts.writeAccess != nil {
			writeAccess = *opts.writeAccess
		}
		if err := mgr.UpdatePluginLibraries(ctx, id, libs, allLibs, writeAccess); err != nil {
			return err
		}
	}
	if opts.linkByUsername != nil || opts.createUsers != nil {
		return mgr.UpdatePluginAuth(ctx, id, gg.Or(opts.linkByUsername, cur.LinkByUsername), gg.Or(opts.createUsers, cur.CreateUsers))
	}
	return nil
}

// applyValidatedEdits updates the allowed hosts and the SQLite max size, after checking the size.
func applyValidatedEdits(ctx context.Context, mgr pluginManager, cur *model.Plugin, opts pluginEditOptions) error {
	id := cur.ID
	var sqliteMaxSize int64
	if opts.sqliteMaxSize != nil {
		size, err := number.ParseSize(*opts.sqliteMaxSize)
		if err != nil {
			return fmt.Errorf("--sqlite-max-size: %w", err)
		}
		sqliteMaxSize = size
	}
	if opts.allowedHosts != nil || opts.restrictHosts != nil {
		hosts := cur.AllowedHosts
		if opts.allowedHosts != nil {
			parsed, err := listToJSON("allowed-hosts", *opts.allowedHosts)
			if err != nil {
				return err
			}
			hosts = parsed
		}
		// an explicit list means "restrict to these hosts"
		restrict := gg.Or(opts.restrictHosts, opts.allowedHosts != nil || cur.RestrictHosts)
		if err := mgr.UpdatePluginHosts(ctx, id, hosts, restrict); err != nil {
			return err
		}
	}
	if opts.sqliteMaxSize != nil {
		if err := mgr.UpdatePluginSQLiteMaxSize(ctx, id, sqliteMaxSize); err != nil {
			return err
		}
	}
	return nil
}

// listToJSON accepts either a JSON array (starts with '[') or a comma-separated
// list and returns the JSON-array form the manager stores.
func listToJSON(flag, value string) (string, error) {
	items, err := parseList(flag, value)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(items)
	return string(b), err
}

// parseList reads a list flag given either as a JSON array of strings or as
// comma-separated values.
func parseList(flag, value string) ([]string, error) {
	items := []string{}
	if strings.HasPrefix(strings.TrimSpace(value), "[") {
		if err := json.Unmarshal([]byte(value), &items); err != nil {
			return nil, fmt.Errorf("invalid JSON in --%s: %w", flag, err)
		}
		return items, nil
	}
	for item := range strings.SplitSeq(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items, nil
}

// userIDsToJSON resolves each --users entry, a username or a user ID, to the
// user ID that the plugin host services check.
func userIDsToJSON(ctx context.Context, ds model.DataStore, value string) (string, error) {
	entries, err := parseList("users", value)
	if err != nil {
		return "", err
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		u, err := getUser(ctx, entry, ds)
		if err != nil {
			return "", fmt.Errorf("unknown user %q in --users: %w", entry, err)
		}
		ids = append(ids, u.ID)
	}
	b, err := json.Marshal(ids)
	return string(b), err
}

// librariesToJSON accepts either a JSON array (starts with '[') or a
// comma-separated list of integer IDs and returns the JSON-array form stored.
func librariesToJSON(value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "[]", nil
	}
	if strings.HasPrefix(strings.TrimSpace(value), "[") {
		if !json.Valid([]byte(value)) {
			return "", errors.New("invalid JSON in --libraries")
		}
		return value, nil
	}
	ids := []int{}
	for l := range strings.SplitSeq(value, ",") {
		if l = strings.TrimSpace(l); l != "" {
			id, err := strconv.Atoi(l)
			if err != nil {
				return "", fmt.Errorf("invalid library ID %q: must be an integer", l)
			}
			ids = append(ids, id)
		}
	}
	b, err := json.Marshal(ids)
	return string(b), err
}

var pluginRescanCmd = &cobra.Command{
	Use:   "rescan",
	Short: "Re-discover plugins in the plugins folder",
	Run: func(cmd *cobra.Command, args []string) {
		requirePluginsEnabled(cmd.Context())
		_, ctx := getAdminContext(cmd.Context())
		mgr := GetPluginManager(ctx)
		if err := rescanPlugins(ctx, mgr); err != nil {
			log.FatalContext(ctx, "Failed to rescan plugins", "error", err)
		}
	},
}

func rescanPlugins(ctx context.Context, mgr pluginManager) error {
	return mgr.RescanPlugins(ctx)
}
