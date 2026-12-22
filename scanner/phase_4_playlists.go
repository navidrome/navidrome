package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	ppl "github.com/google/go-pipeline/pkg/pipeline"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/playlists"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/slice"
)

type phasePlaylists struct {
	ctx           context.Context //nolint:containedctx // phase runs under a single scan ctx
	scanState     *scanState
	ds            model.DataStore
	pls           playlists.Playlists
	refreshed     atomic.Uint32
	pendingImport bool
}

func createPhasePlaylists(ctx context.Context, scanState *scanState, ds model.DataStore, pls playlists.Playlists) *phasePlaylists {
	return &phasePlaylists{
		ctx:       ctx,
		scanState: scanState,
		ds:        ds,
		pls:       pls,
	}
}

func (p *phasePlaylists) description() string {
	return "Import/update playlists"
}

func (p *phasePlaylists) producer() ppl.Producer[*model.Folder] {
	return ppl.NewProducer(p.produce, ppl.Name("load folders with playlists from db"))
}

func (p *phasePlaylists) produce(put func(entry *model.Folder)) error {
	if !conf.Server().AutoImportPlaylists {
		slog.InfoContext(p.ctx, "Playlists will not be imported, AutoImportPlaylists is set to false")
		return nil
	}

	// Resolve the admin at phase time (the producer runs late in the scan), so an
	// admin created while the scan was in progress is picked up. Assigned once,
	// before any put() below, so the channel send synchronizes it with the stages.
	admin, err := p.ds.User().FindFirstAdmin(p.ctx)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return fmt.Errorf("finding admin user: %w", err)
	}
	noAdmin := admin == nil || admin.ID == ""
	if noAdmin {
		return p.deferImport()
	}
	p.ctx = request.WithUser(p.ctx, *admin)

	if p.scanState.purgeMissing() {
		if err := p.purgeMissingPlaylists(); err != nil {
			slog.ErrorContext(p.ctx, "Scanner: Error purging missing playlists", "error", err)
			return err
		}
	}

	// When recovering a deferred import, scan all playlist folders, not just touched ones.
	pending, err := p.importPending()
	if err != nil {
		return fmt.Errorf("checking pending playlist import: %w", err)
	}
	p.pendingImport = pending
	var cursor model.FolderCursor
	if p.pendingImport {
		cursor, err = p.ds.Folder().GetAllWithPlaylists(p.ctx)
	} else {
		cursor, err = p.ds.Folder().GetTouchedWithPlaylists(p.ctx)
	}
	if err != nil {
		return fmt.Errorf("loading folders with playlists: %w", err)
	}

	count := 0
	slog.DebugContext(p.ctx, "Scanner: Checking playlists that may need refresh", "pendingImport", p.pendingImport)
	for folder, err := range cursor {
		if err != nil {
			return fmt.Errorf("loading folder with playlists: %w", err)
		}
		count++
		put(&folder)
	}
	if count == 0 {
		slog.DebugContext(p.ctx, "Scanner: No playlists need refreshing")
	} else {
		slog.DebugContext(p.ctx, "Scanner: Found folders with playlists that may need refreshing", "count", count)
	}

	return nil
}

// deferImport records the pending-import flag so a later scan with an admin can
// import the playlists, and returns an error if the flag can't be persisted (so
// the scan does not complete as successful without recording the recovery).
func (p *phasePlaylists) deferImport() error {
	err := p.ds.WithTxRetry(p.ctx, func(ctx context.Context, tx model.DataStore) error {
		return tx.Property().Put(ctx, consts.PlaylistsImportPendingFlagKey, "1")
	}, "scanner: defer playlist import")
	if err != nil {
		return fmt.Errorf("recording pending playlist import: %w", err)
	}
	slog.WarnContext(p.ctx, "Playlists will not be imported, as there are no admin users yet. "+
		"They will be imported automatically once an admin user is created.")
	return nil
}

// purgeMissingPlaylists deletes synced playlists whose file is gone, trusting only folders that were
// scanned in this run and are not marked missing.
func (p *phasePlaylists) purgeMissingPlaylists() error {
	synced, err := p.ds.Playlist().GetAll(p.ctx, model.QueryOptions{
		Filters: sqlb.And{sqlb.Eq{"playlist.sync": true}, sqlb.NotEq{"playlist.path": ""}},
	})
	if err != nil {
		return fmt.Errorf("loading synced playlists: %w", err)
	}
	matcher := model.NewLibraryMatcher(p.scanState.libraries)
	var gone model.Playlists
	for _, pls := range synced {
		dir := filepath.Dir(pls.Path)
		lib, ok := matcher.FindLibrary(dir)
		if !ok || p.scanState.failedLibs[lib.ID] {
			continue
		}
		if _, err := os.Stat(pls.Path); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		// Joining with "." gives a bare UNC root the trailing separator that Rel needs. Without it,
		// Rel hangs before Go 1.28 (golang/go#79784).
		rel, err := filepath.Rel(filepath.Join(lib.Path, "."), dir)
		if err != nil || !p.scanState.walked(lib.ID, rel) {
			continue
		}
		folder, err := p.ds.Folder().GetByPath(p.ctx, lib, rel)
		if errors.Is(err, model.ErrNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("loading folder of playlist %s: %w", pls.Path, err)
		}
		if folder.Missing || !folder.UpdateAt.After(lib.LastScanAt) {
			continue
		}
		gone = append(gone, pls)
	}
	if len(gone) == 0 {
		return nil
	}
	candidates := slice.Map(gone, func(pls model.Playlist) string { return pls.ID })
	err = p.ds.WithTxRetry(p.ctx, func(ctx context.Context, tx model.DataStore) error {
		// The owner may have turned sync off since the candidates were loaded.
		var err error
		gone, err = tx.Playlist().GetAll(ctx, model.QueryOptions{
			Filters: sqlb.And{sqlb.Eq{"playlist.id": candidates}, sqlb.Eq{"playlist.sync": true}},
		})
		if err != nil || len(gone) == 0 {
			return err
		}
		return tx.Playlist().Delete(ctx, slice.Map(gone, func(pls model.Playlist) string { return pls.ID })...)
	}, "scanner: purge missing playlists")
	if err != nil {
		return fmt.Errorf("deleting playlists: %w", err)
	}
	if len(gone) == 0 {
		return nil
	}
	for _, pls := range gone {
		slog.InfoContext(p.ctx, "Scanner: Removed playlist whose file is gone", "name", pls.Name, "path", pls.Path)
		if path := pls.UploadedImagePath(); path != "" {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				slog.WarnContext(p.ctx, "Scanner: Could not remove playlist image", "path", path, "error", err)
			}
		}
	}
	p.scanState.changesDetected.Store(true)
	return nil
}

func (p *phasePlaylists) importPending() (bool, error) {
	v, err := p.ds.Property().DefaultGet(p.ctx, consts.PlaylistsImportPendingFlagKey, "0")
	return v == "1", err
}

func (p *phasePlaylists) stages() []ppl.Stage[*model.Folder] {
	return []ppl.Stage[*model.Folder]{
		ppl.NewStage(p.processPlaylistsInFolder, ppl.Name("process playlists in folder"), ppl.Concurrency(3)),
	}
}

func (p *phasePlaylists) processPlaylistsInFolder(folder *model.Folder) (*model.Folder, error) {
	files, err := os.ReadDir(folder.AbsolutePath())
	if err != nil {
		slog.ErrorContext(p.ctx, "Scanner: Error reading files", "folder", folder, "error", err)
		p.scanState.sendWarning(err.Error())
		return folder, nil
	}
	for _, f := range files {
		started := time.Now()
		if strings.HasPrefix(f.Name(), ".") {
			continue
		}
		if !model.IsValidPlaylist(f.Name()) {
			continue
		}
		// BFR: Check if playlist needs to be refreshed (timestamp, sync flag, etc)
		pls, err := p.pls.ImportFromFolder(p.ctx, folder, f.Name())
		if err != nil {
			continue
		}
		if pls.IsSmartPlaylist() {
			slog.Debug("Scanner: Imported smart playlist", "name", pls.Name, "lastUpdated", pls.UpdatedAt, "path", pls.Path, "elapsed", time.Since(started))
		} else {
			slog.Debug("Scanner: Imported playlist", "name", pls.Name, "lastUpdated", pls.UpdatedAt, "path", pls.Path, "numTracks", len(pls.Tracks), "elapsed", time.Since(started))
		}
		item := model.ArtworkQueueItem{ItemKind: model.KindPlaylistArtwork.Prefix(), ItemID: pls.ID, ImageType: model.ImageTypePrimary,
			Priority: model.ArtworkPriorityScan}
		if err := p.ds.ArtworkQueue().Enqueue(p.ctx, item); err != nil {
			slog.WarnContext(p.ctx, "Scanner: could not enqueue playlist artwork", "id", pls.ID, "error", err)
		}
		p.refreshed.Add(1)
	}
	return folder, nil
}

func (p *phasePlaylists) finalize(err error) error {
	refreshed := p.refreshed.Load()
	level := slog.LevelInfo
	if refreshed == 0 {
		level = slog.LevelDebug
	} else {
		p.scanState.changesDetected.Store(true)
	}
	if p.pendingImport && err == nil {
		if derr := p.ds.Property().Delete(p.ctx, consts.PlaylistsImportPendingFlagKey); derr != nil {
			slog.WarnContext(p.ctx, "Scanner: Could not clear pending playlist-import flag", "error", derr)
		}
	}
	slog.Log(p.ctx, level, "Scanner: Finished refreshing playlists", "refreshed", refreshed, "error", err)
	return err
}

var _ phase[*model.Folder] = (*phasePlaylists)(nil)
