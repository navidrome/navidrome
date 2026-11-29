package insights

type Data struct {
	InsightsID string `json:"id"`
	Version    string `json:"version"`
	Uptime     int64  `json:"uptime"`
	// Platform is the app store or hosting provider this instance runs on, self-declared via ND_PLATFORM
	Platform string `json:"platform,omitempty"`
	// DBSize is the size in bytes of the main database file, without its WAL file
	DBSize int64 `json:"dbSize,omitempty"`
	Build  struct {
		// build settings used by the Go compiler
		Settings  map[string]string `json:"settings"`
		GoVersion string            `json:"goVersion"`
	} `json:"build"`
	OS struct {
		Type          string `json:"type"`
		Distro        string `json:"distro,omitempty"`
		Version       string `json:"version,omitempty"`
		Containerized bool   `json:"containerized"`
		Arch          string `json:"arch"`
		NumCPU        int    `json:"numCPU"`
		Package       string `json:"package,omitempty"`
	} `json:"os"`
	// FFmpeg.Version is the major version only; MPV.Version is major.minor, as mpv is still 0.x
	FFmpeg BinaryInfo `json:"ffmpeg"`
	MPV    BinaryInfo `json:"mpv"`
	Mem    struct {
		Alloc      uint64 `json:"alloc"`
		TotalAlloc uint64 `json:"totalAlloc"`
		Sys        uint64 `json:"sys"`
		NumGC      uint32 `json:"numGC"`
	} `json:"mem"`
	FS struct {
		Music  *FSInfo `json:"music,omitempty"`
		Data   *FSInfo `json:"data,omitempty"`
		Cache  *FSInfo `json:"cache,omitempty"`
		Backup *FSInfo `json:"backup,omitempty"`
	} `json:"fs"`
	Library struct {
		Tracks        int64            `json:"tracks"`
		Albums        int64            `json:"albums"`
		Artists       int64            `json:"artists"`
		Playlists     int64            `json:"playlists"`
		Shares        int64            `json:"shares"`
		Radios        int64            `json:"radios"`
		Libraries     int64            `json:"libraries"`
		ActiveUsers   int64            `json:"activeUsers"`
		ActivePlayers map[string]int64 `json:"activePlayers,omitempty"`
		FileSuffixes  map[string]int64 `json:"fileSuffixes,omitempty"`
		MissingFiles  int64            `json:"missingFiles"`
		TotalSize     int64            `json:"totalSize"`
		// Scan durations are in milliseconds, from the last successful scan of all libraries of each type
		LastFullScanDuration  int64 `json:"lastFullScanDuration,omitempty"`
		LastQuickScanDuration int64 `json:"lastQuickScanDuration,omitempty"`
	} `json:"library"`
	Config struct {
		LogLevel                 string `json:"logLevel,omitempty"`
		LogFileConfigured        bool   `json:"logFileConfigured,omitempty"`
		TLSConfigured            bool   `json:"tlsConfigured,omitempty"`
		ScannerEnabled           bool   `json:"scannerEnabled,omitempty"`
		ScannerExtractor         string `json:"scannerExtractor,omitempty"`
		ScanSchedule             string `json:"scanSchedule,omitempty"`
		ScanWatcherWait          uint64 `json:"scanWatcherWait,omitempty"`
		ScanOnStartup            bool   `json:"scanOnStartup,omitempty"`
		ScanPurgeMissing         string `json:"scanPurgeMissing,omitempty"`
		ScanFollowSymlinks       bool   `json:"scanFollowSymlinks,omitempty"`
		ScanIgnoreDotFolders     bool   `json:"scanIgnoreDotFolders,omitempty"`
		ScanRespectNoMedia       bool   `json:"scanRespectNoMedia,omitempty"`
		EnableScheduledDBAnalyze bool   `json:"enableScheduledDBAnalyze,omitempty"`
		TranscodingCacheSize     string `json:"transcodingCacheSize,omitempty"`
		ImageCacheSize           string `json:"imageCacheSize,omitempty"`
		EnableArtworkPrecache    bool   `json:"enableArtworkPrecache,omitempty"`
		EnableDownloads          bool   `json:"enableDownloads,omitempty"`
		EnableSharing            bool   `json:"enableSharing,omitempty"`
		EnableStarRating         bool   `json:"enableStarRating,omitempty"`
		EnableLastFM             bool   `json:"enableLastFM,omitempty"`
		EnableListenBrainz       bool   `json:"enableListenBrainz,omitempty"`
		EnableDeezer             bool   `json:"enableDeezer,omitempty"`
		EnableMediaFileCoverArt  bool   `json:"enableMediaFileCoverArt,omitempty"`
		EnableJukebox            bool   `json:"enableJukebox,omitempty"`
		EnablePrometheus         bool   `json:"enablePrometheus,omitempty"`
		EnableArtworkUpload      bool   `json:"enableArtworkUpload,omitempty"`
		CoverArtQuality          int    `json:"coverArtQuality,omitempty"`
		EnableWebPEncoding       bool   `json:"enableWebPEncoding,omitempty"`
		UICoverArtSize           int    `json:"uiCoverArtSize,omitempty"`
		EnableCoverAnimation     bool   `json:"enableCoverAnimation,omitempty"`
		EnableNowPlaying         bool   `json:"enableNowPlaying,omitempty"`
		SessionTimeout           uint64 `json:"sessionTimeout,omitempty"`
		SearchFullString         bool   `json:"searchFullString,omitempty"`
		SearchBackend            string `json:"searchBackend,omitempty"`
		RecentlyAddedBy          string `json:"recentlyAddedBy,omitempty"`
		RecentlyAddedByModTime   bool   `json:"recentlyAddedByModTime,omitempty"`
		PreferSortTags           bool   `json:"preferSortTags,omitempty"`
		BackupSchedule           string `json:"backupSchedule,omitempty"`
		BackupCount              int    `json:"backupCount,omitempty"`
		DevActivityPanel         bool   `json:"devActivityPanel,omitempty"`
		DefaultBackgroundURLSet  bool   `json:"defaultBackgroundURL,omitempty"`
		HasSmartPlaylists        bool   `json:"hasSmartPlaylists,omitempty"`
		ReverseProxyConfigured   bool   `json:"reverseProxyConfigured,omitempty"`
		HasCustomPID             bool   `json:"hasCustomPID,omitempty"`
		HasCustomTags            bool   `json:"hasCustomTags,omitempty"`
		EnableJellyfin           bool   `json:"enableJellyfin,omitempty"`
		JellyfinQuickConnect     bool   `json:"jellyfinQuickConnect,omitempty"`
		JellyfinAutoDiscovery    bool   `json:"jellyfinAutoDiscovery,omitempty"`
	} `json:"config"`
	Plugins map[string]PluginInfo `json:"plugins,omitempty"`
}

type PluginInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// BinaryInfo describes an external program. Version is "other" for git and date-stamped builds.
type BinaryInfo struct {
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
}

type FSInfo struct {
	Type string `json:"type,omitempty"`
}
