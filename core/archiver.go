package core

import (
	"archive/zip"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/artwork"
	"github.com/navidrome/navidrome/core/stream"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/utils/slice"
	"github.com/navidrome/navidrome/utils/str"
)

const archiveCoverArtSize = 500

type Archiver interface {
	ZipAlbum(ctx context.Context, id string, format string, bitrate int, w io.Writer) error
	ZipArtist(ctx context.Context, id string, format string, bitrate int, w io.Writer) error
	ZipShare(ctx context.Context, s *model.Share, w io.Writer) error
	ZipPlaylist(ctx context.Context, id string, format string, bitrate int, w io.Writer) error
}

func NewArchiver(ms stream.MediaStreamer, decider stream.TranscodeDecider, ds model.DataStore, shares Share, artwork artwork.Artwork) Archiver {
	return &archiver{ds: ds, ms: ms, decider: decider, shares: shares, artwork: artwork}
}

type archiver struct {
	ds      model.DataStore
	ms      stream.MediaStreamer
	decider stream.TranscodeDecider
	shares  Share
	artwork artwork.Artwork
}

func (a *archiver) ZipAlbum(ctx context.Context, id string, format string, bitrate int, out io.Writer) error {
	return a.zipAlbums(ctx, id, format, bitrate, out, sqlb.Eq{"album_id": id}, model.ArtworkID{})
}

func (a *archiver) ZipArtist(ctx context.Context, id string, format string, bitrate int, out io.Writer) error {
	// Match by album-artist participation, not the deprecated album_artist_id
	// column (first album artist only), so co-album-artists are included too.
	filter := sqlb.And{
		persistence.SongFilters.ByArtistID(id, model.RoleAlbumArtist),
		sqlb.Eq{"missing": false},
	}
	return a.zipAlbums(ctx, id, format, bitrate, out, filter, model.Artist{ID: id}.CoverArtID())
}

// zipAlbums writes the songs matching filters to out. rootArt, when set, is added to the archive root.
func (a *archiver) zipAlbums(ctx context.Context, id string, format string, bitrate int, out io.Writer, filters sqlb.Sqlizer, rootArt model.ArtworkID) error {
	mfs, err := a.ds.MediaFile().GetAll(ctx, model.QueryOptions{Filters: filters, Sort: "album"})
	if err != nil {
		log.Error(ctx, "Error loading mediafiles from artist", "id", id, err)
		return err
	}

	z := createZipWriter(out, format, bitrate)
	albums := slice.GroupOrdered(mfs, func(mf model.MediaFile) string { return mf.AlbumID })
	folders := albumFolders(albums)
	items := make([]archiveItem, 0, len(mfs)+len(albums)+1)
	for _, album := range albums {
		discs := slice.Group(album, func(mf model.MediaFile) int { return mf.DiscNumber })
		isMultiDisc := len(discs) > 1
		folder := folders[album[0].AlbumID]
		log.Debug(ctx, "Zipping album", "name", album[0].Album, "artist", album[0].AlbumArtist, "folder", folder,
			"format", format, "bitrate", bitrate, "isMultiDisc", isMultiDisc, "numTracks", len(album))
		for _, mf := range album {
			req := a.resolveRequest(ctx, &mf, format, bitrate)
			file := a.albumFilename(mf, req.Format, isMultiDisc, folder)
			items = append(items, trackItem(mf, req, file))
		}
		// After the tracks, so a slow artwork lookup doesn't delay the first bytes.
		items = append(items, coverItem(ctx, album[0].AlbumCoverArtID(), folder))
	}
	items = append(items, coverItem(ctx, rootArt, ""))
	if err := a.writeZipItems(ctx, z, items); err != nil {
		// Close finalises whatever tracks were already written; tracks without
		// a stream are not present in the archive.
		_ = z.Close()
		return err
	}
	err = z.Close()
	if err != nil {
		log.Error(ctx, "Error closing zip file", "id", id, err)
	}
	return err
}

func createZipWriter(out io.Writer, format string, bitrate int) *zip.Writer {
	z := zip.NewWriter(out)
	comment := "Downloaded from Navidrome"
	if format != "raw" && format != "" {
		comment = fmt.Sprintf("%s, transcoded to %s %dbps", comment, format, bitrate)
	}
	_ = z.SetComment(comment)
	return z
}

// albumDisambiguators are tried in order; the first one whose values are distinct across the clashing
// albums wins. One album may have an empty value: it keeps the plain name, which the others can't clash with.
var albumDisambiguators = []func(model.MediaFile) string{
	func(mf model.MediaFile) string { return mf.Tags.First(model.TagAlbumVersion) },
	func(mf model.MediaFile) string {
		// Reissues share Year (often the original's) but not ReleaseYear.
		if y := cmp.Or(mf.ReleaseYear, mf.Year); y != 0 {
			return strconv.Itoa(y)
		}
		return ""
	},
	func(mf model.MediaFile) string { return mf.MbzAlbumType },
	func(mf model.MediaFile) string { return mf.Tags.First(model.TagRecordLabel) },
	func(mf model.MediaFile) string { return mf.CatalogNum },
	func(mf model.MediaFile) string { return mf.AlbumID[:min(6, len(mf.AlbumID))] },
	func(mf model.MediaFile) string { return mf.AlbumID },
}

// albumFolders maps each album id to its zip folder. Albums whose names sanitize to the
// same folder get a " [suffix]" from the first disambiguator that tells them all apart.
func albumFolders(albums [][]model.MediaFile) map[string]string {
	byName := map[string][]model.MediaFile{}
	for _, album := range albums {
		name := str.SanitizeFilename(album[0].FullAlbumName())
		byName[name] = append(byName[name], album[0])
	}
	folders := make(map[string]string, len(albums))
	for name, group := range byName {
		if len(group) == 1 {
			folders[group[0].AlbumID] = name
			continue
		}
	fields:
		for _, field := range albumDisambiguators {
			ids := make(map[string]string, len(group)) // suffix -> album id
			for _, mf := range group {
				s := str.SanitizeFilename(field(mf))
				if _, dup := ids[s]; dup {
					continue fields
				}
				ids[s] = mf.AlbumID
			}
			for s, id := range ids {
				folders[id] = name
				if s != "" {
					folders[id] = fmt.Sprintf("%s [%s]", name, s)
				}
			}
			break
		}
	}
	return folders
}

func (a *archiver) albumFilename(mf model.MediaFile, format string, isMultiDisc bool, folder string) string {
	_, file := filepath.Split(mf.Path)
	if format != "raw" {
		file = strings.TrimSuffix(file, mf.Suffix) + format
	}
	if isMultiDisc {
		file = fmt.Sprintf("Disc %02d/%s", mf.DiscNumber, file)
	}
	return fmt.Sprintf("%s/%s", folder, file)
}

// ZipShare takes an already-loaded share: Share.Load records a visit, so
// loading it again here would count every download twice.
func (a *archiver) ZipShare(ctx context.Context, s *model.Share, out io.Writer) error {
	if !s.Downloadable {
		return model.ErrNotAuthorized
	}
	log.Debug(ctx, "Zipping share", "name", s.ID, "format", s.Format, "bitrate", s.MaxBitRate, "numTracks", len(s.Tracks))
	// The share is the authorization (as in the public image handler): an anonymous lookup would
	// hide a private playlist. Only the cover read is elevated.
	coverCtx := request.WithUser(ctx, model.User{IsAdmin: true})
	return a.zipMediaFiles(ctx, s.ID, s.ID, s.Format, s.MaxBitRate, out, s.Tracks, coverCtx, s.CoverArtID(), false)
}

func (a *archiver) ZipPlaylist(ctx context.Context, id string, format string, bitrate int, out io.Writer) error {
	pls, err := a.ds.Playlist().GetWithTracks(ctx, id, true, false)
	if err != nil {
		log.Error(ctx, "Error loading mediafiles from playlist", "id", id, err)
		return err
	}
	mfs := pls.MediaFiles()
	log.Debug(ctx, "Zipping playlist", "name", pls.Name, "format", format, "bitrate", bitrate, "numTracks", len(mfs))
	return a.zipMediaFiles(ctx, id, pls.Name, format, bitrate, out, mfs, ctx, pls.CoverArtID(), true)
}

func (a *archiver) zipMediaFiles(ctx context.Context, id, name string, format string, bitrate int, out io.Writer, mfs model.MediaFiles, coverCtx context.Context, coverArt model.ArtworkID, addM3U bool) error {
	z := createZipWriter(out, format, bitrate)

	zippedMfs := make(model.MediaFiles, len(mfs))
	items := make([]archiveItem, 0, len(mfs)+1)
	for idx, mf := range mfs {
		req := a.resolveRequest(ctx, &mf, format, bitrate)
		file := a.playlistFilename(mf, req.Format, idx)
		items = append(items, trackItem(mf, req, file))
		mf.Path = file
		zippedMfs[idx] = mf
	}
	items = append(items, coverItem(coverCtx, coverArt, ""))
	if err := a.writeZipItems(ctx, z, items); err != nil {
		_ = z.Close()
		return err
	}

	// Add M3U file if requested
	if addM3U && len(zippedMfs) > 0 {
		plsName := str.SanitizeFilename(name)
		w, err := z.CreateHeader(&zip.FileHeader{
			Name:     plsName + ".m3u",
			Modified: mfs[0].UpdatedAt,
			Method:   zip.Store,
		})
		if err != nil {
			log.Error(ctx, "Error creating playlist zip entry", err)
			return err
		}

		_, err = w.Write([]byte(zippedMfs.ToM3U8(plsName, false)))
		if err != nil {
			log.Error(ctx, "Error writing m3u in zip", err)
			return err
		}
	}

	err := z.Close()
	if err != nil {
		log.Error(ctx, "Error closing zip file", "id", id, err)
	}
	return err
}

func (a *archiver) playlistFilename(mf model.MediaFile, format string, idx int) string {
	ext := mf.Suffix
	if format != "" && format != "raw" {
		ext = format
	}
	return fmt.Sprintf("%02d - %s - %s.%s", idx+1, str.SanitizeFilename(mf.Artist), str.SanitizeFilename(mf.Title), ext)
}

func (a *archiver) resolveRequest(ctx context.Context, mf *model.MediaFile, format string, bitrate int) stream.Request {
	if format == "" || format == "raw" {
		return stream.Request{Format: "raw"}
	}
	return a.decider.ResolveRequest(ctx, mf, format, bitrate, 0)
}

type archiveTrack struct {
	mf       model.MediaFile
	req      stream.Request
	filename string
}

// archiveItem is one ordered entry of an archive: either a track or a cover image.
type archiveItem struct {
	track      *archiveTrack
	coverCtx   context.Context
	coverArtID model.ArtworkID
	coverDir   string
}

func trackItem(mf model.MediaFile, req stream.Request, filename string) archiveItem {
	return archiveItem{track: &archiveTrack{mf: mf, req: req, filename: filename}}
}

func coverItem(ctx context.Context, artID model.ArtworkID, dir string) archiveItem {
	return archiveItem{coverCtx: ctx, coverArtID: artID, coverDir: dir}
}

// archiveDownloadConcurrency is how many tracks of one archive may be opened
// ahead of the one being copied. When a transcode limit applies to the request
// it returns 1, so an archive holds at most one transcode slot at a time, just
// like a sequential download. Prefetching multiple uncached tracks could
// otherwise take the slots another archive needs for its first track, making it
// abort even though sequential downloads would both succeed. Anonymous requests
// have no per-user limiter bucket, so a per-user limit alone does not disable
// their look-ahead; a global limit always does.
func archiveDownloadConcurrency(ctx context.Context) int {
	t := conf.Server().Transcoding
	if t.MaxConcurrent > 0 {
		return 1
	}
	if t.MaxConcurrentPerUser > 0 {
		if user, ok := request.UserFrom(ctx); ok && user.UserName != "" {
			return 1
		}
	}
	c := t.DownloadConcurrency
	if c < 1 {
		c = 1
	}
	return c
}

// writeZipItems writes items to z in order. A transcoded track starts transcoding
// as soon as its stream is opened, so opening tracks ahead of time makes their
// transcodes overlap while zip entries still land in their original order (the
// zip writer is not safe for concurrent use). At most archiveDownloadConcurrency
// tracks are in flight at once.
//
// A track rejected by the transcode limiter while prefetching is retried when
// its turn comes: the limiter may be full because of other clients, and that
// can clear up by then. A rejection at its turn aborts the archive, as in a
// sequential download. Any other failure to open a track is logged and that
// track is skipped.
func (a *archiver) writeZipItems(ctx context.Context, z *zip.Writer, items []archiveItem) error {
	concurrency := archiveDownloadConcurrency(ctx)
	trackIdx := make([]int, 0, len(items)) // track ordinal -> item index
	itemOrd := make([]int, len(items))     // item index -> track ordinal
	for i := range items {
		itemOrd[i] = -1
		if items[i].track != nil {
			itemOrd[i] = len(trackIdx)
			trackIdx = append(trackIdx, i)
		}
	}
	trackAt := func(ord int) *archiveTrack { return items[trackIdx[ord]].track }

	streams := make([]io.ReadCloser, len(trackIdx))
	closeStream := func(ord int) {
		r := streams[ord]
		if r == nil {
			return
		}
		streams[ord] = nil
		if err := r.Close(); err != nil && log.IsGreaterOrEqualTo(log.LevelDebug) {
			t := trackAt(ord)
			log.Error(ctx, "Error closing stream", "id", t.mf.ID, "file", t.mf.AbsolutePath(), err)
		}
	}
	defer func() {
		for ord := range streams {
			closeStream(ord)
		}
	}()

	// open starts track ord and reports whether the track is settled (stream
	// opened, or skipped after a non-limiter error). A limiter rejection during
	// prefetch returns false without error, to be retried at the track's turn;
	// at the turn itself it is returned as the error that aborts the archive.
	open := func(ord int, atTurn bool) (bool, error) {
		t := trackAt(ord)
		r, err := a.openArchiveStream(ctx, &t.mf, t.req)
		if err == nil {
			streams[ord] = r
			return true, nil
		}
		if errors.Is(err, stream.ErrTooManyTranscodes) {
			if atTurn {
				return false, err
			}
			return false, nil
		}
		return true, nil
	}

	nextOpen := 0 // first track ordinal not yet opened or skipped
	for i := range items {
		item := &items[i]
		if item.track == nil {
			a.addCoverArtToZip(item.coverCtx, z, item.coverArtID, item.coverDir)
			continue
		}
		ord := itemOrd[i]

		// Tracks are always processed in order, so ord is either already open
		// (prefetched or skipped) or is exactly the next one to open.
		if ord == nextOpen {
			if _, err := open(ord, true); err != nil {
				return err
			}
			nextOpen++
		}
		for nextOpen < len(trackIdx) && nextOpen < ord+concurrency {
			settled, err := open(nextOpen, false)
			if err != nil {
				return err
			}
			if !settled {
				break // limiter is full; retry when this track's turn comes
			}
			nextOpen++
		}

		r := streams[ord]
		if r == nil {
			continue // skipped: opening this track failed
		}
		a.copyTrackToZip(ctx, z, trackAt(ord), r)
		closeStream(ord)
	}
	return nil
}

func (a *archiver) openArchiveStream(ctx context.Context, mf *model.MediaFile, req stream.Request) (io.ReadCloser, error) {
	path := mf.AbsolutePath()

	// Open the source before writing the zip entry header so a rejection
	// (limiter, missing file, etc.) does not leave an empty entry in the
	// archive.
	var r io.ReadCloser
	var err error
	if req.Format != "raw" {
		r, err = a.ms.NewStream(ctx, mf, req)
	} else {
		r, err = os.Open(path)
	}
	if err != nil {
		log.Error(ctx, "Error opening file for zipping", "file", path, "format", req.Format, err)
	}
	return r, err
}

func (a *archiver) copyTrackToZip(ctx context.Context, z *zip.Writer, t *archiveTrack, r io.Reader) {
	path := t.mf.AbsolutePath()
	w, err := z.CreateHeader(&zip.FileHeader{
		Name:     t.filename,
		Modified: t.mf.UpdatedAt,
		Method:   zip.Store,
	})
	if err != nil {
		log.Error(ctx, "Error creating zip entry", "file", path, err)
		return
	}
	if _, err := io.Copy(w, r); err != nil {
		log.Error(ctx, "Error zipping file", "file", path, err)
	}
}

// addCoverArtToZip adds the cover as dir/folder.<ext>. Errors are logged, never returned.
func (a *archiver) addCoverArtToZip(ctx context.Context, z *zip.Writer, artID model.ArtworkID, dir string) {
	if artID.ID == "" {
		return
	}
	// Buffered so a failed read leaves no empty entry.
	data, err := a.readCoverArt(ctx, artID)
	if errors.Is(err, artwork.ErrUnavailable) || errors.Is(err, model.ErrNotFound) {
		log.Debug(ctx, "No cover art to add to zip", "artID", artID)
		return
	}
	if err != nil {
		log.Warn(ctx, "Error reading cover art for zipping", "artID", artID, err)
		return
	}
	ext := coverArtExtension(data)
	if ext == "" {
		log.Warn(ctx, "Unknown cover art image type, not adding it to zip", "artID", artID)
		return
	}
	w, err := z.CreateHeader(&zip.FileHeader{
		Name:     path.Join(dir, "folder."+ext),
		Modified: time.Now(),
		Method:   zip.Store,
	})
	if err != nil {
		log.Warn(ctx, "Error creating cover art zip entry", "artID", artID, err)
		return
	}
	if _, err = w.Write(data); err != nil {
		log.Warn(ctx, "Error zipping cover art", "artID", artID, err)
	}
}

func (a *archiver) readCoverArt(ctx context.Context, artID model.ArtworkID) ([]byte, error) {
	img, err := a.artwork.Get(ctx, artID, archiveCoverArtSize, false)
	if err != nil {
		return nil, err
	}
	defer img.Close()
	return io.ReadAll(img)
}

// coverArtExtension takes the type from the image bytes, because resizing may re-encode the image.
func coverArtExtension(data []byte) string {
	switch http.DetectContentType(data) {
	case "image/jpeg":
		return "jpg"
	case "image/png":
		return "png"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	}
	return ""
}
