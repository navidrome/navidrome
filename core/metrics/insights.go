package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Masterminds/squirrel"
	"github.com/google/uuid"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/core/ffmpeg"
	"github.com/navidrome/navidrome/core/metrics/insights"
	"github.com/navidrome/navidrome/core/playback/mpv"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/plugins"
	"github.com/navidrome/navidrome/server/events"
	"github.com/navidrome/navidrome/utils/httpclient"
	"github.com/navidrome/navidrome/utils/singleton"
)

type Insights interface {
	Run(ctx context.Context)
	LastRun(ctx context.Context) (timestamp time.Time, success bool)
}

var (
	insightsID string
)

type insightsCollector struct {
	ds         model.DataStore
	ffmpeg     binary
	mpv        binary
	lastRun    atomic.Int64
	lastStatus atomic.Bool
}

func GetInstance(ds model.DataStore, ff ffmpeg.FFmpeg) Insights {
	return singleton.GetInstance(func() *insightsCollector {
		id, err := ds.Property().Get(context.TODO(), consts.InsightsIDKey)
		if err != nil {
			log.Trace("Could not get Insights ID from DB. Creating one", err)
			id = uuid.NewString()
			err = ds.Property().Put(context.TODO(), consts.InsightsIDKey, id)
			if err != nil {
				log.Trace("Could not save Insights ID to DB", err)
			}
		}
		insightsID = id
		return &insightsCollector{ds: ds, ffmpeg: ff, mpv: mpvBinary{}}
	})
}

func (c *insightsCollector) Run(ctx context.Context) {
	for {
		// Refresh admin context on each iteration to handle cases where
		// admin user wasn't available on previous runs
		insightsCtx := auth.WithAdminUser(ctx, c.ds)
		u, _ := request.UserFrom(insightsCtx)
		if !u.IsAdmin {
			log.Trace(insightsCtx, "No admin user available, skipping insights collection")
		} else {
			c.sendInsights(insightsCtx)
		}
		select {
		case <-time.After(consts.InsightsUpdateInterval):
			continue
		case <-ctx.Done():
			return
		}
	}
}

func (c *insightsCollector) LastRun(context.Context) (timestamp time.Time, success bool) {
	t := c.lastRun.Load()
	return time.UnixMilli(t), c.lastStatus.Load()
}

func (c *insightsCollector) sendInsights(ctx context.Context) {
	count, err := c.ds.User().CountAll(ctx, model.QueryOptions{})
	if err != nil {
		log.Trace(ctx, "Could not check user count", err)
		return
	}
	if count == 0 {
		log.Trace(ctx, "No users found, skipping Insights data collection")
		return
	}
	hc := httpclient.New(consts.DefaultHttpClientTimeOut)
	data := c.collect(ctx)
	if data == nil {
		return
	}
	body := bytes.NewReader(data)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, consts.InsightsEndpoint, body)
	if err != nil {
		log.Trace(ctx, "Could not create Insights request", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		log.Trace(ctx, "Could not send Insights data", err)
		return
	}
	log.Info(ctx, "Sent Insights data (for details see http://navidrome.org/docs/getting-started/insights", "data",
		string(data), "server", consts.InsightsEndpoint, "status", resp.Status)
	c.lastRun.Store(time.Now().UnixMilli())
	c.lastStatus.Store(resp.StatusCode < 300)
	resp.Body.Close()
}

func buildInfo() (map[string]string, string) {
	bInfo := map[string]string{}
	var version string
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Value == "" {
				continue
			}
			bInfo[setting.Key] = setting.Value
		}
		version = info.GoVersion
	}
	return bInfo, version
}

func getFSInfo(path string) *insights.FSInfo {
	var info insights.FSInfo

	// Normalize the path
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil
	}
	absPath = filepath.Clean(absPath)

	fsType, err := getFilesystemType(absPath)
	if err != nil {
		return nil
	}
	info.Type = fsType
	return &info
}

// installedPackage returns the official installer format used, as written by our own packagers.
func installedPackage() string {
	data, _ := os.ReadFile(filepath.Join(conf.Server().DataFolder.String(), ".package"))
	return strings.TrimSpace(string(data))
}

// hostingPlatform is env-based, not a file, as app stores can only inject env vars into our image.
func hostingPlatform() string {
	return strings.TrimSpace(os.Getenv("ND_PLATFORM"))
}

// dbFileSize returns 0 for in-memory databases and for paths it cannot stat.
func dbFileSize(dsn string) int64 {
	path := db.FilePath(dsn)
	if path == "" {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// ffmpegMajorVersion maps git builds ("N-113000-g...") and date-stamped builds to "other".
func ffmpegMajorVersion(version string) string {
	major, _, _ := strings.Cut(strings.TrimPrefix(version, "n"), ".")
	major, _, _ = strings.Cut(major, "-")
	if n, err := strconv.Atoi(major); err != nil || n < 1 || n > 99 {
		return "other"
	}
	return major
}

// mpvMinorVersion keeps major.minor, as every mpv release so far is 0.x.
func mpvMinorVersion(version string) string {
	parts := strings.SplitN(strings.TrimPrefix(version, "v"), ".", 3)
	if len(parts) < 2 {
		return "other"
	}
	if _, err := strconv.Atoi(parts[0]); err != nil {
		return "other"
	}
	if _, err := strconv.Atoi(parts[1]); err != nil {
		return "other"
	}
	return parts[0] + "." + parts[1]
}

// binary is the part of an external program that insights reports.
type binary interface {
	IsAvailable() bool
	Version(ctx context.Context) string
}

type mpvBinary struct{}

func (mpvBinary) IsAvailable() bool                  { return mpv.IsAvailable() }
func (mpvBinary) Version(ctx context.Context) string { return mpv.Version(ctx) }

func binaryInfo(ctx context.Context, b binary, version func(string) string) insights.BinaryInfo {
	info := insights.BinaryInfo{Available: b.IsAvailable()}
	if info.Available {
		info.Version = version(b.Version(ctx))
	}
	return info
}

func (c *insightsCollector) lastScanDuration(ctx context.Context, key string) int64 {
	value, _ := c.ds.Property().DefaultGet(ctx, key, "")
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0
	}
	return d.Milliseconds()
}

var (
	staticDataOnce sync.Once
	staticDataVal  insights.Data
)

func staticData(ctx context.Context, ff, mp binary) insights.Data {
	staticDataOnce.Do(func() { staticDataVal = buildStaticData(ctx, ff, mp) })
	return staticDataVal
}

func buildStaticData(ctx context.Context, ff, mp binary) insights.Data {
	// Basic info
	data := insights.Data{
		InsightsID: insightsID,
		Version:    consts.Version,
	}

	// Build info
	data.Build.Settings, data.Build.GoVersion = buildInfo()
	data.OS.Containerized = consts.InContainer

	// Install info
	data.OS.Package = installedPackage()
	data.Platform = hostingPlatform()

	// OS info
	data.OS.Type = runtime.GOOS
	data.OS.Arch = runtime.GOARCH
	data.OS.NumCPU = runtime.NumCPU()
	data.OS.Version, data.OS.Distro = getOSVersion(ctx)

	// External programs
	data.FFmpeg = binaryInfo(ctx, ff, ffmpegMajorVersion)
	data.MPV = binaryInfo(ctx, mp, mpvMinorVersion)

	// FS info
	data.FS.Music = getFSInfo(conf.Server().MusicFolder)
	data.FS.Data = getFSInfo(conf.Server().DataFolder.String())
	if conf.Server().CacheFolder.String() != "" {
		data.FS.Cache = getFSInfo(conf.Server().CacheFolder.String())
	}
	if conf.Server().Backup.Path.String() != "" {
		data.FS.Backup = getFSInfo(conf.Server().Backup.Path.String())
	}

	// Config info
	data.Config.LogLevel = conf.Server().LogLevel
	data.Config.LogFileConfigured = conf.Server().LogFile != ""
	data.Config.TLSConfigured = conf.Server().TLSEnabled()
	data.Config.DefaultBackgroundURLSet = conf.Server().UILoginBackgroundURL == consts.DefaultUILoginBackgroundURL
	data.Config.EnableArtworkPrecache = conf.Server().EnableArtworkPrecache
	data.Config.EnableArtworkUpload = conf.Server().EnableArtworkUpload
	data.Config.CoverArtQuality = conf.Server().CoverArtQuality
	data.Config.EnableWebPEncoding = conf.Server().EnableWebPEncoding
	data.Config.UICoverArtSize = conf.Server().UICoverArtSize
	data.Config.EnableCoverAnimation = conf.Server().EnableCoverAnimation
	data.Config.EnableNowPlaying = conf.Server().EnableNowPlaying
	data.Config.EnableDownloads = conf.Server().EnableDownloads
	data.Config.EnableSharing = conf.Server().EnableSharing
	data.Config.EnableStarRating = conf.Server().EnableStarRating
	data.Config.EnableLastFM = conf.Server().LastFM.Enabled && conf.Server().LastFM.ApiKey != "" && conf.Server().LastFM.Secret != ""
	data.Config.EnableListenBrainz = conf.Server().ListenBrainz.Enabled
	data.Config.EnableDeezer = conf.Server().Deezer.Enabled
	data.Config.EnableMediaFileCoverArt = conf.Server().EnableMediaFileCoverArt
	data.Config.EnableJukebox = conf.Server().Jukebox.Enabled
	data.Config.EnablePrometheus = conf.Server().Prometheus.Enabled
	data.Config.TranscodingCacheSize = conf.Server().TranscodingCacheSize
	data.Config.ImageCacheSize = conf.Server().ImageCacheSize
	data.Config.SessionTimeout = uint64(math.Trunc(conf.Server().SessionTimeout.Seconds()))
	data.Config.SearchFullString = conf.Server().Search.FullString
	data.Config.SearchBackend = conf.Server().Search.Backend
	data.Config.RecentlyAddedBy = conf.Server().RecentlyAddedBy
	data.Config.RecentlyAddedByModTime = conf.Server().RecentlyAddedBy == consts.RecentlyAddedByModTime
	data.Config.PreferSortTags = conf.Server().PreferSortTags
	data.Config.BackupSchedule = conf.Server().Backup.Schedule
	data.Config.BackupCount = conf.Server().Backup.Count
	data.Config.DevActivityPanel = conf.Server().DevActivityPanel
	data.Config.ScannerEnabled = conf.Server().Scanner.Enabled
	data.Config.ScannerExtractor = conf.Server().Scanner.Extractor
	data.Config.ScanSchedule = conf.Server().Scanner.Schedule
	data.Config.ScanWatcherWait = uint64(math.Trunc(conf.Server().Scanner.WatcherWait.Seconds()))
	data.Config.ScanOnStartup = conf.Server().Scanner.ScanOnStartup
	data.Config.ScanPurgeMissing = conf.Server().Scanner.PurgeMissing
	data.Config.ScanFollowSymlinks = conf.Server().Scanner.FollowSymlinks
	data.Config.ScanIgnoreDotFolders = conf.Server().Scanner.IgnoreDotFolders
	data.Config.ScanRespectNoMedia = conf.Server().Scanner.RespectNoMedia
	data.Config.EnableScheduledDBAnalyze = conf.Server().EnableScheduledDBAnalyze
	data.Config.ReverseProxyConfigured = conf.Server().ExtAuth.TrustedSources != ""
	data.Config.HasCustomPID = conf.Server().PID.Track != consts.DefaultTrackPID || conf.Server().PID.Album != consts.DefaultAlbumPID
	data.Config.HasCustomTags = len(conf.Server().Tags) > 0
	data.Config.EnableJellyfin = conf.Server().Jellyfin.Enabled
	data.Config.JellyfinQuickConnect = conf.Server().Jellyfin.QuickConnect
	data.Config.JellyfinAutoDiscovery = conf.Server().Jellyfin.AutoDiscovery

	return data
}

func (c *insightsCollector) collect(ctx context.Context) []byte {
	data := staticData(ctx, c.ffmpeg, c.mpv)
	data.Uptime = time.Since(consts.ServerStart).Milliseconds() / 1000
	data.DBSize = dbFileSize(conf.Server().DbPath)

	// Library info
	var err error
	data.Library.Tracks, err = c.ds.MediaFile().CountAll(ctx)
	if err != nil {
		log.Trace(ctx, "Error reading tracks count", err)
	}
	data.Library.Albums, err = c.ds.Album().CountAll(ctx)
	if err != nil {
		log.Trace(ctx, "Error reading albums count", err)
	}
	data.Library.Artists, err = c.ds.Artist().CountAll(ctx)
	if err != nil {
		log.Trace(ctx, "Error reading artists count", err)
	}
	data.Library.Playlists, err = c.ds.Playlist().CountAll(ctx)
	if err != nil {
		log.Trace(ctx, "Error reading playlists count", err)
	}
	data.Library.Shares, err = c.ds.Share().CountAll(ctx)
	if err != nil {
		log.Trace(ctx, "Error reading shares count", err)
	}
	data.Library.Radios, err = c.ds.Radio().CountAll(ctx)
	if err != nil {
		log.Trace(ctx, "Error reading radios count", err)
	}
	libs, err := c.ds.Library().GetAll(ctx)
	if err != nil {
		log.Trace(ctx, "Error reading libraries", err)
	}
	data.Library.Libraries = int64(len(libs))
	for _, lib := range libs {
		data.Library.MissingFiles += int64(lib.TotalMissingFiles)
		data.Library.TotalSize += lib.TotalSize
	}
	data.Library.LastFullScanDuration = c.lastScanDuration(ctx, consts.LastFullScanDurationKey)
	data.Library.LastQuickScanDuration = c.lastScanDuration(ctx, consts.LastQuickScanDurationKey)
	if slices.ContainsFunc(libs, func(lib model.Library) bool { return lib.PIDAlbum != "" || lib.PIDTrack != "" }) {
		data.Config.HasCustomPID = true
	}
	data.Library.ActiveUsers, err = c.ds.User().CountAll(ctx, model.QueryOptions{
		Filters: squirrel.Gt{"last_access_at": time.Now().Add(-7 * 24 * time.Hour)},
	})
	if err != nil {
		log.Trace(ctx, "Error reading active users count", err)
	}
	data.Library.FileSuffixes, err = c.ds.MediaFile().CountBySuffix(ctx)
	if err != nil {
		log.Trace(ctx, "Error reading file suffixes count", err)
	}

	// Check for smart playlists
	data.Config.HasSmartPlaylists, err = c.hasSmartPlaylists(ctx)
	if err != nil {
		log.Trace(ctx, "Error checking for smart playlists", err)
	}

	// Collect plugins if permitted and enabled
	if conf.Server().DevEnablePluginsInsights && conf.Server().Plugins.Enabled {
		data.Plugins = c.collectPlugins(ctx)
	}

	// Collect active players if permitted
	if conf.Server().DevEnablePlayerInsights {
		data.Library.ActivePlayers, err = c.ds.Player().CountByClient(ctx, model.QueryOptions{
			Filters: squirrel.Gt{"last_seen": time.Now().Add(-7 * 24 * time.Hour)},
		})
		if err != nil {
			log.Trace(ctx, "Error reading active players count", err)
		}
	}

	// Memory info
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	data.Mem.Alloc = m.Alloc
	data.Mem.TotalAlloc = m.TotalAlloc
	data.Mem.Sys = m.Sys
	data.Mem.NumGC = m.NumGC

	// Marshal to JSON
	resp, err := json.Marshal(data)
	if err != nil {
		log.Trace(ctx, "Could not marshal Insights data", err)
		return nil
	}
	return resp
}

// hasSmartPlaylists checks if there are any smart playlists (playlists with rules)
func (c *insightsCollector) hasSmartPlaylists(ctx context.Context) (bool, error) {
	count, err := c.ds.Playlist().CountAll(ctx, model.QueryOptions{
		Filters: squirrel.And{squirrel.NotEq{"rules": ""}, squirrel.NotEq{"rules": nil}},
	})
	return count > 0, err
}

// collectPlugins collects information about installed plugins
func (c *insightsCollector) collectPlugins(_ context.Context) map[string]insights.PluginInfo {
	// TODO Fix import/inject cycles
	manager := plugins.GetManager(c.ds, events.GetBroker(), nil)
	info := manager.GetPluginInfo()

	result := make(map[string]insights.PluginInfo, len(info))
	for name, p := range info {
		result[name] = insights.PluginInfo{
			Name:    p.Name,
			Version: p.Version,
		}
	}
	return result
}
