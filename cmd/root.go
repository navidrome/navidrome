package cmd

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/artwork"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/resources"
	"github.com/navidrome/navidrome/scanner"
	"github.com/navidrome/navidrome/scheduler"
	"github.com/navidrome/navidrome/server/backgrounds"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/sync/errgroup"

	// Import adapters to register them
	_ "github.com/navidrome/navidrome/adapters/deezer"
	_ "github.com/navidrome/navidrome/adapters/gotaglib"
	_ "github.com/navidrome/navidrome/adapters/lastfm"
	_ "github.com/navidrome/navidrome/adapters/listenbrainz"
)

var (
	cfgFile  string
	noBanner bool

	rootCmd = &cobra.Command{
		Use:   "navidrome",
		Short: "Navidrome is a self-hosted music server and streamer",
		Long: `Navidrome is a self-hosted music server and streamer.
Complete documentation is available at https://www.navidrome.org/docs`,
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			preRun()
		},
		Run: func(cmd *cobra.Command, args []string) {
			if err := runNavidrome(cmd.Context()); err != nil {
				log.Fatal("Fatal error in Navidrome. Aborting", "error", err)
			}
		},
		PostRun: func(cmd *cobra.Command, args []string) {
			postRun()
		},
		Version: consts.Version,
	}
)

// Execute runs the root cobra command, which will start the Navidrome server by calling the runNavidrome function.
func Execute() {
	ctx, cancel := mainContext(context.Background())
	defer cancel()

	rootCmd.SetVersionTemplate(`{{println .Version}}`)
	if err := rootCmd.ExecuteContext(ctx); err != nil {
		log.Fatal(err.Error())
	}
}

func preRun() {
	if !noBanner {
		println(resources.Banner())
	}
	conf.Load(noBanner)
}

func postRun() {
	slog.Info("Navidrome stopped, bye.")
}

// runNavidrome is the main entry point for the Navidrome server. It starts all the services and blocks.
// If any of the services returns an error, it stops the others and returns that error, so the caller can
// exit with a non-zero code. If the context is cancelled (a signal or a service stop), it returns nil.
func runNavidrome(parentCtx context.Context) error {
	defer db.Init(parentCtx)()

	g, ctx := errgroup.WithContext(parentCtx)
	g.Go(startServer(ctx))
	g.Go(startSignaller(ctx))
	g.Go(startScheduler(ctx))
	g.Go(startPlaybackServer(ctx))
	g.Go(startJellyfinDiscovery(ctx))
	g.Go(schedulePeriodicBackup(ctx))
	g.Go(startInsightsCollector(ctx))
	g.Go(scheduleDBAnalyzer(ctx))
	g.Go(startPluginManager(ctx))
	artworkWorker := CreateArtworkWorker()
	g.Go(startArtworkWorker(ctx, artworkWorker))
	g.Go(scheduleArtworkHousekeeping(ctx, artworkWorker))
	g.Go(runInitialScan(ctx))
	if conf.Server().DevAPIv1 {
		g.Go(syncBrowsableTags(ctx))
	}
	if conf.Server().Scanner.Enabled {
		g.Go(startScanWatcher(ctx))
		g.Go(schedulePeriodicScan(ctx))
	} else {
		slog.WarnContext(ctx, "Automatic Scanning is DISABLED")
	}

	// Errors caused by a normal shutdown are not failures
	if err := g.Wait(); err != nil && parentCtx.Err() == nil {
		return err
	}
	return nil
}

// syncBrowsableTags runs only in the server, because CLI commands can run with different tag settings.
func syncBrowsableTags(ctx context.Context) func() error {
	return func() error {
		if err := CreateDataStore().Tag().SyncBrowsableTags(ctx); err != nil {
			slog.ErrorContext(ctx, "Error indexing browsable tags. Some tag values may be missing", "error", err)
		}
		return nil
	}
}

// mainContext returns a context that is cancelled when the process receives a signal to exit.
func mainContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(ctx,
		os.Interrupt,
		syscall.SIGHUP,
		syscall.SIGTERM,
		syscall.SIGABRT,
	)
}

// startServer starts the Navidrome web server, adding all the necessary routers.
func startServer(ctx context.Context) func() error {
	return func() error {
		a := CreateServer()
		a.MountRouter("Native API", consts.URLPathNativeAPI, CreateNativeAPIRouter(ctx))
		a.MountRouter("Subsonic API", consts.URLPathSubsonicAPI, CreateSubsonicAPIRouter(ctx))
		a.MountRouter("Public Endpoints", consts.URLPathPublic, CreatePublicRouter())
		if conf.Server().LastFM.Enabled {
			a.MountRouter("LastFM Auth", consts.URLPathNativeAPI+"/lastfm", CreateLastFMRouter())
		}
		if conf.Server().ListenBrainz.Enabled {
			a.MountRouter("ListenBrainz Auth", consts.URLPathNativeAPI+"/listenbrainz", CreateListenBrainzRouter())
		}
		if conf.Server().Jellyfin.Enabled {
			a.MountRouter("Jellyfin API", consts.URLPathJellyfinAPI, CreateJellyfinAPIRouter(ctx))
		}
		if conf.Server().DevAPIv1 {
			a.MountRouter("API v1", consts.URLPathAPIv1, CreateAPIv1Router(ctx))
		}
		if conf.Server().Prometheus.Enabled {
			p := CreatePrometheus()
			// blocking call because takes <100ms but useful if fails
			p.WriteInitialMetrics(ctx)
			a.MountRouter("Prometheus metrics", conf.Server().Prometheus.MetricsPath, p.GetHandler())
		}
		if conf.Server().DevEnableProfiler {
			a.MountRouter("Profiling", "/debug", profilerHandler())
		}
		if strings.HasPrefix(conf.Server().UILoginBackgroundURL, "/") {
			a.MountRouter("Background images", conf.Server().UILoginBackgroundURL, backgrounds.NewHandler(ctx))
		}
		return a.Run(ctx, conf.Server().Address, conf.Server().Port, conf.Server().TLSCert, conf.Server().TLSKey)
	}
}

// profilerHandler returns the pprof handler. net/http/pprof resolves the profile
// name from the raw request path, so the BasePath has to come off first.
func profilerHandler() http.Handler {
	// A trailing or root slash would make StripPrefix drop the leading slash chi needs.
	basePath := strings.TrimRight(conf.Server().BasePath, "/")
	return http.StripPrefix(basePath, middleware.Profiler())
}

// schedulePeriodicScan schedules a periodic scan of the music library, if configured.
func schedulePeriodicScan(ctx context.Context) func() error {
	return func() error {
		schedule := conf.Server().Scanner.Schedule
		if schedule == "" {
			slog.InfoContext(ctx, "Periodic scan is DISABLED")
			return nil
		}

		s := CreateScanner(ctx)
		schedulerInstance := scheduler.GetInstance()

		slog.Info("Scheduling periodic scan", "schedule", schedule)
		_, err := schedulerInstance.Add(schedule, func() {
			_, err := s.ScanAll(ctx, false)
			if err != nil {
				slog.ErrorContext(ctx, "Error executing periodic scan", "error", err)
			}
		})
		if err != nil {
			slog.ErrorContext(ctx, "Error scheduling periodic scan", "error", err)
		}
		return nil
	}
}

// librariesWithChangedPID returns the names of the libraries whose effective PID config differs from
// the one used by their last finished scan
func librariesWithChangedPID(ctx context.Context, ds model.DataStore) ([]string, error) {
	libs, err := ds.Library().GetAll(ctx)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, lib := range libs {
		if lib.PIDChanged() {
			names = append(names, lib.Name)
		}
	}
	return names, nil
}

// runInitialScan runs an initial scan of the music library if needed.
func runInitialScan(ctx context.Context) func() error {
	return func() error {
		ds := CreateDataStore()
		fullScanRequired, err := ds.Property().DefaultGet(ctx, consts.FullScanAfterMigrationFlagKey, "0")
		if err != nil {
			return err
		}
		inProgress, err := ds.Library().ScanInProgress(ctx)
		if err != nil {
			return err
		}
		pidChangedLibs, err := librariesWithChangedPID(ctx, ds)
		if err != nil {
			return err
		}
		scanOnStartup := conf.Server().Scanner.Enabled && conf.Server().Scanner.ScanOnStartup
		scanNeeded := scanOnStartup || inProgress || fullScanRequired == "1" || len(pidChangedLibs) > 0
		time.Sleep(2 * time.Second) // Wait 2 seconds before the initial scan
		if scanNeeded {
			s := CreateScanner(ctx)
			switch {
			case fullScanRequired == "1":
				slog.WarnContext(ctx, "Full scan required after migration")
				_ = ds.Property().Delete(ctx, consts.FullScanAfterMigrationFlagKey)
			case len(pidChangedLibs) > 0:
				// Includes never-scanned libraries. The scanner rescans in full only the ones that need it
				slog.WarnContext(ctx, "Libraries with a new or changed PID config, scanning", "libraries", pidChangedLibs)
			case inProgress:
				slog.WarnContext(ctx, "Resuming interrupted scan")
			default:
				slog.Info("Executing initial scan")
			}

			_, err = s.ScanAll(ctx, fullScanRequired == "1")
			if err != nil {
				slog.ErrorContext(ctx, "Scan failed", "error", err)
			} else {
				slog.InfoContext(ctx, "Scan completed")
			}
		} else {
			slog.DebugContext(ctx, "Initial scan not needed")
		}
		return nil
	}
}

func startScanWatcher(ctx context.Context) func() error {
	return func() error {
		if conf.Server().Scanner.WatcherWait == 0 {
			slog.Debug("Folder watcher is DISABLED")
			return nil
		}
		w := CreateScanWatcher(ctx)
		err := w.Run(ctx)
		if err != nil {
			slog.Error("Error starting watcher", "error", err)
		}
		return nil
	}
}

func schedulePeriodicBackup(ctx context.Context) func() error {
	return func() error {
		schedule := conf.Server().Backup.Schedule
		if schedule == "" {
			slog.InfoContext(ctx, "Periodic backup is DISABLED")
			return nil
		}

		schedulerInstance := scheduler.GetInstance()

		slog.Info("Scheduling periodic backup", "schedule", schedule)
		_, err := schedulerInstance.Add(schedule, func() {
			start := time.Now()
			path, err := db.Backup(ctx)
			elapsed := time.Since(start)
			if err != nil {
				slog.ErrorContext(ctx, "Error backing up database", "elapsed", elapsed, "error", err)
				return
			}
			slog.InfoContext(ctx, "Backup complete", "elapsed", elapsed, "path", path)

			count, err := db.Prune(ctx)
			if err != nil {
				slog.ErrorContext(ctx, "Error pruning database", "error", err)
			} else if count > 0 {
				slog.InfoContext(ctx, "Successfully pruned old files", "count", count)
			} else {
				slog.InfoContext(ctx, "No backups pruned")
			}
		})

		return err
	}
}

func scheduleDBAnalyzer(ctx context.Context) func() error {
	return func() error {
		if !conf.Server().EnableScheduledDBAnalyze {
			slog.InfoContext(ctx, "Scheduled DB analysis is DISABLED")
			return nil
		}
		slog.InfoContext(ctx, "Scheduling DB analysis check", "schedule", consts.DBAnalyzeCheckSchedule)
		schedulerInstance := scheduler.GetInstance()
		_, err := schedulerInstance.Add(consts.DBAnalyzeCheckSchedule, func() {
			release, ok := scanner.LockForMaintenance()
			if !ok {
				slog.DebugContext(ctx, "Skipping DB analysis check because a scan is in progress")
				return
			}
			defer release()
			if _, err := db.OptimizeIfNeeded(ctx); err != nil {
				slog.ErrorContext(ctx, "Error analyzing DB", "error", err)
			}
		})
		return err
	}
}

// startScheduler starts the Navidrome scheduler, which is used to run periodic tasks.
func startScheduler(ctx context.Context) func() error {
	return func() error {
		slog.InfoContext(ctx, "Starting scheduler")
		schedulerInstance := scheduler.GetInstance()
		schedulerInstance.Run(ctx)
		return nil
	}
}

// startInsightsCollector starts the Navidrome Insight Collector, if configured.
func startInsightsCollector(ctx context.Context) func() error {
	return func() error {
		if !conf.Server().EnableInsightsCollector {
			slog.InfoContext(ctx, "Insight Collector is DISABLED")
			return nil
		}
		slog.InfoContext(ctx, "Starting Insight Collector")
		select {
		case <-time.After(conf.Server().DevInsightsInitialDelay):
		case <-ctx.Done():
			return nil
		}
		ic := CreateInsights()
		ic.Run(ctx)
		return nil
	}
}

// startJellyfinDiscovery never returns an error: a discovery failure must not stop the server.
func startJellyfinDiscovery(ctx context.Context) func() error {
	return func() error {
		if !conf.Server().Jellyfin.Enabled || !conf.Server().Jellyfin.AutoDiscovery {
			slog.Debug("Jellyfin auto-discovery is DISABLED")
			return nil
		}
		CreateJellyfinDiscovery().Serve(ctx)
		return nil
	}
}

// startPlaybackServer starts the Navidrome playback server, if configured.
// It is responsible for the Jukebox functionality
func startPlaybackServer(ctx context.Context) func() error {
	return func() error {
		if !conf.Server().Jukebox.Enabled {
			slog.Debug("Jukebox is DISABLED")
			return nil
		}
		slog.InfoContext(ctx, "Starting Jukebox service")
		playbackInstance := GetPlaybackServer()
		return playbackInstance.Run(ctx)
	}
}

// startArtworkWorker starts the background artwork acquisition worker. It always
// runs; the queue is simply empty until something enqueues work into it.
func startArtworkWorker(ctx context.Context, worker *artwork.Worker) func() error {
	return func() error {
		slog.InfoContext(ctx, "Starting artwork worker")
		// The scanner writes to the DB for its whole run; competing for the write lock makes both fail.
		worker.PauseWhile(scanner.IsScanning)
		return worker.Run(ctx)
	}
}

// outsideScan runs a DB maintenance job unless a scan is running, and keeps a scan from starting
// until it ends; both write to the DB, and competing for the lock can make either fail.
func outsideScan(ctx context.Context, job string, run func(context.Context) error) {
	release, ok := scanner.LockForMaintenance()
	if !ok {
		slog.DebugContext(ctx, "Skipping "+job+" because a scan is in progress")
		return
	}
	defer release()
	if err := run(ctx); err != nil {
		slog.ErrorContext(ctx, "Error running "+job, "error", err)
	}
}

// scheduleArtworkHousekeeping registers the recurring missing-state and prune jobs, and
// reports an artwork config change without acting on it.
func scheduleArtworkHousekeeping(ctx context.Context, worker *artwork.Worker) func() error {
	return func() error {
		schedulerInstance := scheduler.GetInstance()

		if _, err := schedulerInstance.Add(consts.ArtworkEnqueueMissingSchedule, func() {
			outsideScan(ctx, "artwork missing-state recheck", worker.EnqueueMissingAll)
		}); err != nil {
			slog.ErrorContext(ctx, "Error scheduling artwork missing-state recheck", "error", err)
		}

		if _, err := schedulerInstance.Add(consts.ArtworkPruneSchedule, func() {
			outsideScan(ctx, "artwork prune", worker.RunPrune)
		}); err != nil {
			slog.ErrorContext(ctx, "Error scheduling artwork prune", "error", err)
		}

		// Also run the missing-row recheck once at startup so a never-scanned entity is picked up
		// immediately, not only on the next hourly tick (e.g. after enabling the feature).
		outsideScan(ctx, "artwork missing-state recheck", worker.EnqueueMissingAll)

		if err := worker.ReconcileConfig(ctx); err != nil {
			slog.ErrorContext(ctx, "Error checking the artwork config fingerprint", "error", err)
		}
		return nil
	}
}

// startPluginManager starts the plugin manager, if configured.
func startPluginManager(ctx context.Context) func() error {
	return func() error {
		manager := GetPluginManager(ctx)
		if !conf.Server().Plugins.Enabled {
			slog.Debug("Plugin system is DISABLED")
			return nil
		}
		slog.InfoContext(ctx, "Starting plugin manager")
		return manager.Start(ctx)
	}
}

// TODO: Implement some struct tags to map flags to viper

func init() {
	cobra.OnInitialize(func() {
		conf.InitConfig(cfgFile, true)
	})

	rootCmd.PersistentFlags().StringVarP(&cfgFile, "configfile", "c", "", `config file (default "./navidrome.toml")`)
	rootCmd.PersistentFlags().BoolVarP(&noBanner, "nobanner", "n", false, `don't show banner`)
	rootCmd.PersistentFlags().String("musicfolder", viper.GetString("musicfolder"), "folder where your music is stored")
	rootCmd.PersistentFlags().String("datafolder", viper.GetString("datafolder"), "folder to store application data (DB), needs write access")
	rootCmd.PersistentFlags().String("cachefolder", viper.GetString("cachefolder"), "folder to store cache data (transcoding, images...), needs write access")
	rootCmd.PersistentFlags().StringP("loglevel", "l", viper.GetString("loglevel"), "log level, possible values: error, info, debug, trace")
	rootCmd.PersistentFlags().String("logfile", viper.GetString("logfile"), "log file path, if not set logs will be printed to stderr")

	_ = viper.BindPFlag("musicfolder", rootCmd.PersistentFlags().Lookup("musicfolder"))
	_ = viper.BindPFlag("datafolder", rootCmd.PersistentFlags().Lookup("datafolder"))
	_ = viper.BindPFlag("cachefolder", rootCmd.PersistentFlags().Lookup("cachefolder"))
	_ = viper.BindPFlag("loglevel", rootCmd.PersistentFlags().Lookup("loglevel"))
	_ = viper.BindPFlag("logfile", rootCmd.PersistentFlags().Lookup("logfile"))

	rootCmd.Flags().StringP("address", "a", viper.GetString("address"), "IP address to bind to")
	rootCmd.Flags().IntP("port", "p", viper.GetInt("port"), "HTTP port Navidrome will listen to")
	rootCmd.Flags().String("baseurl", viper.GetString("baseurl"), "base URL to configure Navidrome behind a proxy (ex: /music or http://my.server.com)")
	rootCmd.Flags().String("tlscert", viper.GetString("tlscert"), "optional path to a TLS cert file (enables HTTPS listening)")
	rootCmd.Flags().String("unixsocketperm", viper.GetString("unixsocketperm"), "optional file permission for the unix socket")
	rootCmd.Flags().String("tlskey", viper.GetString("tlskey"), "optional path to a TLS key file (enables HTTPS listening)")

	rootCmd.Flags().Duration("sessiontimeout", viper.GetDuration("sessiontimeout"), "how long Navidrome will wait before closing web ui idle sessions")
	rootCmd.Flags().Duration("scaninterval", viper.GetDuration("scaninterval"), "how frequently to scan for changes in your music library")
	rootCmd.Flags().String("uiloginbackgroundurl", viper.GetString("uiloginbackgroundurl"), "URL to a backaground image used in the Login page")
	rootCmd.Flags().Bool("enabletranscodingconfig", viper.GetBool("enabletranscodingconfig"), "enables transcoding configuration in the UI")
	rootCmd.Flags().Bool("enabletranscodingcancellation", viper.GetBool("enabletranscodingcancellation"), "enables transcoding context cancellation")
	rootCmd.Flags().String("transcodingcachesize", viper.GetString("transcodingcachesize"), "size of transcoding cache")
	rootCmd.Flags().String("imagecachesize", viper.GetString("imagecachesize"), "size of image (art work) cache. set to 0 to disable cache")
	rootCmd.Flags().String("albumplaycountmode", viper.GetString("albumplaycountmode"), "how to compute playcount for albums. absolute (default) or normalized")
	rootCmd.Flags().Bool("autoimportplaylists", viper.GetBool("autoimportplaylists"), "enable/disable .m3u playlist auto-import`")

	rootCmd.Flags().Bool("prometheus.enabled", viper.GetBool("prometheus.enabled"), "enable/disable prometheus metrics endpoint")
	rootCmd.Flags().String("prometheus.metricspath", viper.GetString("prometheus.metricspath"), "http endpoint for prometheus metrics")

	_ = viper.BindPFlag("address", rootCmd.Flags().Lookup("address"))
	_ = viper.BindPFlag("port", rootCmd.Flags().Lookup("port"))
	_ = viper.BindPFlag("tlscert", rootCmd.Flags().Lookup("tlscert"))
	_ = viper.BindPFlag("unixsocketperm", rootCmd.Flags().Lookup("unixsocketperm"))
	_ = viper.BindPFlag("tlskey", rootCmd.Flags().Lookup("tlskey"))
	_ = viper.BindPFlag("baseurl", rootCmd.Flags().Lookup("baseurl"))

	_ = viper.BindPFlag("sessiontimeout", rootCmd.Flags().Lookup("sessiontimeout"))
	_ = viper.BindPFlag("scaninterval", rootCmd.Flags().Lookup("scaninterval"))
	_ = viper.BindPFlag("uiloginbackgroundurl", rootCmd.Flags().Lookup("uiloginbackgroundurl"))

	_ = viper.BindPFlag("prometheus.enabled", rootCmd.Flags().Lookup("prometheus.enabled"))
	_ = viper.BindPFlag("prometheus.metricspath", rootCmd.Flags().Lookup("prometheus.metricspath"))

	_ = viper.BindPFlag("enabletranscodingconfig", rootCmd.Flags().Lookup("enabletranscodingconfig"))
	_ = viper.BindPFlag("enabletranscodingcancellation", rootCmd.Flags().Lookup("enabletranscodingcancellation"))
	_ = viper.BindPFlag("transcodingcachesize", rootCmd.Flags().Lookup("transcodingcachesize"))
	_ = viper.BindPFlag("imagecachesize", rootCmd.Flags().Lookup("imagecachesize"))
}
