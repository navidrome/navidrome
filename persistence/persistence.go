package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/run"
)

type SQLStore struct {
	db                sqlb.DBTX
	library           func() model.LibraryRepository
	folder            func() model.FolderRepository
	album             func() model.AlbumRepository
	artist            func() model.ArtistRepository
	mediaFile         func() model.MediaFileRepository
	genre             func() model.GenreRepository
	tag               func() model.TagRepository
	playlist          func() model.PlaylistRepository
	playQueue         func() model.PlayQueueRepository
	transcoding       func() model.TranscodingRepository
	player            func() model.PlayerRepository
	radio             func() model.RadioRepository
	share             func() model.ShareRepository
	property          func() model.PropertyRepository
	user              func() model.UserRepository
	userProps         func() model.UserPropsRepository
	scrobbleBuf       func() model.ScrobbleBufferRepository
	scrobble          func() model.ScrobbleRepository
	plugin            func() model.PluginRepository
	artwork           func() model.ArtworkRepository
	artworkQueue      func() model.ArtworkQueueRepository
	grant             func() model.GrantRepository
	podcastChannel    func() model.PodcastChannelRepository
	podcastEpisode    func() model.PodcastEpisodeRepository
	podcastTranscript func() model.PodcastTranscriptRepository
	podcastPerson     func() model.PodcastPersonRepository
	podcastPodroll    func() model.PodcastPodrollRepository
	podcastLiveItem   func() model.PodcastLiveItemRepository
	podcastFunding    func() model.PodcastFundingRepository
	podcastImage      func() model.PodcastImageRepository
}

// newSQLStore builds repositories on first use, so a transaction store only pays for the ones its block
// touches.
func newSQLStore(db sqlb.DBTX) *SQLStore {
	// Take dependencies only from s: a repository from another store would run outside this transaction.
	s := &SQLStore{db: db}
	s.library = sync.OnceValue(func() model.LibraryRepository {
		return newLibraryRepository(db, s.artist().(*artistRepository))
	})
	s.folder = sync.OnceValue(func() model.FolderRepository { return newFolderRepository(db) })
	s.album = sync.OnceValue(func() model.AlbumRepository { return newAlbumRepository(db, s.artwork()) })
	s.artist = sync.OnceValue(func() model.ArtistRepository { return newArtistRepository(db, s.artwork()) })
	s.mediaFile = sync.OnceValue(func() model.MediaFileRepository {
		return newMediaFileRepository(db, s.artist(), s.artwork())
	})
	s.genre = sync.OnceValue(func() model.GenreRepository { return newGenreRepository(db) })
	s.tag = sync.OnceValue(func() model.TagRepository { return newTagRepository(db) })
	s.playlist = sync.OnceValue(func() model.PlaylistRepository {
		return newPlaylistRepository(db, s.artwork(), s.artworkQueue())
	})
	s.playQueue = sync.OnceValue(func() model.PlayQueueRepository { return newPlayQueueRepository(db, s.mediaFile()) })
	s.transcoding = sync.OnceValue(func() model.TranscodingRepository { return newTranscodingRepository(db) })
	s.player = sync.OnceValue(func() model.PlayerRepository { return newPlayerRepository(db) })
	s.radio = sync.OnceValue(func() model.RadioRepository { return newRadioRepository(db, s.artwork(), s.artworkQueue()) })
	s.share = sync.OnceValue(func() model.ShareRepository {
		return newShareRepository(db, s.user(), s.album(), s.mediaFile(), s.playlist())
	})
	s.property = sync.OnceValue(func() model.PropertyRepository { return newPropertyRepository(db) })
	s.user = sync.OnceValue(func() model.UserRepository { return newUserRepository(db, s.property()) })
	s.userProps = sync.OnceValue(func() model.UserPropsRepository { return newUserPropsRepository(db) })
	s.scrobbleBuf = sync.OnceValue(func() model.ScrobbleBufferRepository { return newScrobbleBufferRepository(db, s.artist()) })
	s.scrobble = sync.OnceValue(func() model.ScrobbleRepository { return newScrobbleRepository(db) })
	s.plugin = sync.OnceValue(func() model.PluginRepository { return newPluginRepository(db) })
	s.artwork = sync.OnceValue(func() model.ArtworkRepository { return newArtworkRepository(db) })
	s.artworkQueue = sync.OnceValue(func() model.ArtworkQueueRepository { return newArtworkQueueRepository(db) })
	s.grant = sync.OnceValue(func() model.GrantRepository { return newGrantRepository(db) })
	s.podcastChannel = sync.OnceValue(func() model.PodcastChannelRepository {
		return newPodcastChannelRepository(db, s.podcastEpisode())
	})
	s.podcastEpisode = sync.OnceValue(func() model.PodcastEpisodeRepository { return newPodcastEpisodeRepository(db) })
	s.podcastTranscript = sync.OnceValue(func() model.PodcastTranscriptRepository { return newPodcastTranscriptRepository(db) })
	s.podcastPerson = sync.OnceValue(func() model.PodcastPersonRepository { return newPodcastPersonRepository(db) })
	s.podcastPodroll = sync.OnceValue(func() model.PodcastPodrollRepository { return newPodcastPodrollRepository(db) })
	s.podcastLiveItem = sync.OnceValue(func() model.PodcastLiveItemRepository { return newPodcastLiveItemRepository(db) })
	s.podcastFunding = sync.OnceValue(func() model.PodcastFundingRepository { return newPodcastFundingRepository(db) })
	s.podcastImage = sync.OnceValue(func() model.PodcastImageRepository { return newPodcastImageRepository(db) })
	return s
}

func New(conn *sql.DB) model.DataStore {
	return newSQLStore(conn)
}

func (s *SQLStore) Album() model.AlbumRepository {
	return s.album()
}

func (s *SQLStore) Artist() model.ArtistRepository {
	return s.artist()
}

func (s *SQLStore) MediaFile() model.MediaFileRepository {
	return s.mediaFile()
}

func (s *SQLStore) Library() model.LibraryRepository {
	return s.library()
}

func (s *SQLStore) Folder() model.FolderRepository {
	return s.folder()
}

func (s *SQLStore) Genre() model.GenreRepository {
	return s.genre()
}

func (s *SQLStore) Tag() model.TagRepository {
	return s.tag()
}

func (s *SQLStore) PlayQueue() model.PlayQueueRepository {
	return s.playQueue()
}

func (s *SQLStore) Playlist() model.PlaylistRepository {
	return s.playlist()
}

func (s *SQLStore) Property() model.PropertyRepository {
	return s.property()
}

func (s *SQLStore) Radio() model.RadioRepository {
	return s.radio()
}

func (s *SQLStore) UserProps() model.UserPropsRepository {
	return s.userProps()
}

func (s *SQLStore) Share() model.ShareRepository {
	return s.share()
}

func (s *SQLStore) User() model.UserRepository {
	return s.user()
}

func (s *SQLStore) Transcoding() model.TranscodingRepository {
	return s.transcoding()
}

func (s *SQLStore) Player() model.PlayerRepository {
	return s.player()
}

func (s *SQLStore) ScrobbleBuffer() model.ScrobbleBufferRepository {
	return s.scrobbleBuf()
}

func (s *SQLStore) Scrobble() model.ScrobbleRepository {
	return s.scrobble()
}

func (s *SQLStore) Plugin() model.PluginRepository {
	return s.plugin()
}

func (s *SQLStore) Artwork() model.ArtworkRepository {
	return s.artwork()
}

func (s *SQLStore) ArtworkQueue() model.ArtworkQueueRepository {
	return s.artworkQueue()
}

func (s *SQLStore) Grant() model.GrantRepository {
	return s.grant()
}

func (s *SQLStore) PodcastChannel() model.PodcastChannelRepository {
	return s.podcastChannel()
}

func (s *SQLStore) PodcastEpisode() model.PodcastEpisodeRepository {
	return s.podcastEpisode()
}

func (s *SQLStore) PodcastTranscript() model.PodcastTranscriptRepository {
	return s.podcastTranscript()
}

func (s *SQLStore) PodcastPerson() model.PodcastPersonRepository {
	return s.podcastPerson()
}

func (s *SQLStore) PodcastPodroll() model.PodcastPodrollRepository {
	return s.podcastPodroll()
}

func (s *SQLStore) PodcastLiveItem() model.PodcastLiveItemRepository {
	return s.podcastLiveItem()
}

func (s *SQLStore) PodcastFunding() model.PodcastFundingRepository {
	return s.podcastFunding()
}

func (s *SQLStore) PodcastImage() model.PodcastImageRepository {
	return s.podcastImage()
}

func scopeLabel(scope []string) string {
	if len(scope) > 0 {
		return scope[0]
	}
	return ""
}

func (s *SQLStore) WithTx(block func(tx model.DataStore) error, scope ...string) error {
	msg := scopeLabel(scope)
	start := time.Now()
	conn, inTx := s.db.(*sql.DB)
	if !inTx {
		log.Trace("Nested Transaction started", "scope", msg)
		conn = db.Db()
	} else {
		log.Trace("Transaction started", "scope", msg)
	}
	return sqlb.InTx(context.Background(), conn, func(tx sqlb.DBTX) error {
		newDb := newSQLStore(tx)
		err := block(newDb)
		if !inTx {
			log.Trace("Nested Transaction finished", "scope", msg, "elapsed", time.Since(start), err)
		} else {
			log.Trace("Transaction finished", "scope", msg, "elapsed", time.Since(start), err)
		}
		return err
	})
}

func (s *SQLStore) WithTxImmediate(block func(tx model.DataStore) error, scope ...string) error {
	ctx := context.Background()
	return s.WithTx(func(tx model.DataStore) error {
		// Workaround to force the transaction to be upgraded to immediate mode to avoid deadlocks
		// See https://berthub.eu/articles/posts/a-brief-post-on-sqlite3-database-locked-despite-timeout/
		_ = tx.Property().Put(ctx, "tmp_lock_flag", "")
		defer func() {
			_ = tx.Property().Delete(ctx, "tmp_lock_flag")
		}()

		return block(tx)
	}, scope...)
}

// txRetryDelay spaces out reruns of a busy transaction. Each attempt has already waited out the
// busy timeout, so WithTxRetry gives up only after a sustained lock.
var txRetryDelay = 5 * time.Second

const txMaxRetries = 3

func (s *SQLStore) WithTxRetry(ctx context.Context, block func(ctx context.Context, tx model.DataStore) error, scope ...string) error {
	// Inside a transaction, join it: the outer one holds the lock and owns commit and rollback
	if _, ok := s.db.(*sql.DB); !ok {
		return block(ctx, s)
	}
	for attempt := 0; ; attempt++ {
		attemptCtx := ctx
		if attempt < txMaxRetries {
			attemptCtx = sqlb.WithRetry(ctx)
		}
		err := s.WithTx(func(tx model.DataStore) error { return block(attemptCtx, tx) }, scope...)
		if attempt == txMaxRetries || !db.IsBusy(err) {
			return err
		}
		log.Warn(ctx, "Database busy, retrying transaction", "scope", scopeLabel(scope), "attempt", attempt+1, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * txRetryDelay):
		}
	}
}

func (s *SQLStore) GC(ctx context.Context, libraryIDs ...int) error {
	trace := func(ctx context.Context, msg string, f func() error) func() error {
		return func() error {
			start := time.Now()
			err := f()
			log.Debug(ctx, "GC: "+msg, "elapsed", time.Since(start), err)
			return err
		}
	}

	// If libraryIDs are provided, scope operations to those libraries where possible
	scoped := len(libraryIDs) > 0
	if scoped {
		log.Debug(ctx, "GC: Running selective garbage collection", "libraryIDs", libraryIDs)
	}

	err := run.Sequentially(
		trace(ctx, "purge empty albums", func() error { return s.album().(*albumRepository).purgeEmpty(ctx, libraryIDs...) }),
		trace(ctx, "purge empty artists", func() error { return s.artist().(*artistRepository).purgeEmpty(ctx) }),
		trace(ctx, "mark missing artists", func() error { return s.artist().(*artistRepository).markMissing(ctx) }),
		trace(ctx, "purge empty folders", func() error { return s.folder().(*folderRepository).purgeEmpty(ctx, libraryIDs...) }),
		trace(ctx, "clean album annotations", func() error { return s.album().(*albumRepository).cleanAnnotations(ctx) }),
		trace(ctx, "clean artist annotations", func() error { return s.artist().(*artistRepository).cleanAnnotations(ctx) }),
		trace(ctx, "clean media file annotations", func() error { return s.mediaFile().(*mediaFileRepository).cleanAnnotations(ctx) }),
		trace(ctx, "clean playlist annotations", func() error { return s.playlist().(*playlistRepository).cleanAnnotations(ctx) }),
		trace(ctx, "clean media file bookmarks", func() error { return s.mediaFile().(*mediaFileRepository).cleanBookmarks(ctx) }),
		trace(ctx, "purge non used tags", func() error { return s.tag().(*tagRepository).purgeUnused(ctx) }),
		trace(ctx, "remove orphan playlist tracks", func() error { return s.playlist().(*playlistRepository).removeOrphans(ctx) }),
		trace(ctx, "purge idle API grants", func() error {
			_, err := s.grant().DeleteIdle(ctx, time.Now().Add(-consts.APIv1GrantIdleExpiry))
			return err
		}),
	)
	if err != nil {
		return fmt.Errorf("tidying up database: %w", err)
	}
	return nil
}
