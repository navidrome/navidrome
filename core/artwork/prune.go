package artwork

import (
	"context"
	"log/slog"
	"time"

	"github.com/navidrome/navidrome/model"
)

// pruneMinAge guards the window between artwork insert and item_artwork upsert.
const pruneMinAge = time.Hour

func prune(ctx context.Context, ds model.DataStore, store *ImageStore) error {
	start := time.Now()
	defer func() { slog.DebugContext(ctx, "Artwork: Prune finished", "elapsed", time.Since(start)) }()
	repo := ds.Artwork()

	purged, err := repo.PurgeDanglingItems(ctx)
	if err != nil {
		return err
	}
	if purged > 0 {
		slog.InfoContext(ctx, "Artwork: Purged dangling item state", "count", purged)
	}

	// Queue rows for deleted entities would otherwise retry until giveUpAfter (Get -> not found -> failed).
	queuePurged, err := ds.ArtworkQueue().PurgeDangling(ctx)
	if err != nil {
		return err
	}
	if queuePurged > 0 {
		slog.InfoContext(ctx, "Artwork: Purged dangling queue rows", "count", queuePurged)
	}

	// Files younger than the grace window may belong to acquisitions whose rows aren't committed yet.
	cutoff := time.Now().Add(-pruneMinAge)
	orphans, err := repo.PurgeOrphans(ctx, cutoff)
	if err != nil {
		return err
	}
	if orphans > 0 {
		slog.InfoContext(ctx, "Artwork: Removed orphan image rows", "count", orphans)
	}

	// Read after the delete, so the sweep below reclaims the files of the rows just removed.
	mimes, err := repo.GetMimeByHash(ctx)
	if err != nil {
		return err
	}
	removed, err := store.Sweep(ctx, cutoff, func(hash, ext string) bool {
		// A known hash under a stale extension is a superseded mime variant — reclaim it.
		m, ok := mimes[hash]
		return ok && ext == extForMime(m)
	})
	if err != nil {
		return err
	}
	if removed > 0 {
		slog.InfoContext(ctx, "Artwork: Swept stray files", "count", removed)
	}
	return nil
}
