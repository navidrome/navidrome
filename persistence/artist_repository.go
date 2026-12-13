package persistence

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils"
	"github.com/navidrome/navidrome/utils/slice"
	"github.com/navidrome/navidrome/utils/str"
)

type artistRepository struct {
	sqlRepository
	annotations
	artwork     model.ArtworkRepository
	indexGroups utils.IndexGroups
}

type dbArtist struct {
	*model.Artist
	SimilarArtists   string `db:",readonly" json:"-"`
	LibraryStatsJSON string `db:",readonly" json:"-"`
	LibrariesJSON    string `db:",readonly" json:"-"`
}

func (a dbArtist) toModel() *model.Artist { return a.Artist }

type dbSimilarArtist struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

func (a *dbArtist) PostScan() error {
	if a.LibrariesJSON != "" {
		if err := json.Unmarshal([]byte(a.LibrariesJSON), &a.Libraries); err != nil {
			return fmt.Errorf("parsing artist libraries from db: %w", err)
		}
	}
	a.Stats = make(map[model.Role]model.ArtistStats)

	if a.LibraryStatsJSON != "" {
		var rawLibStats map[string]map[string]map[string]int64
		if err := json.Unmarshal([]byte(a.LibraryStatsJSON), &rawLibStats); err != nil {
			return fmt.Errorf("parsing artist stats from db: %w", err)
		}

		for _, stats := range rawLibStats {
			// Sum all libraries roles stats
			for key, stat := range stats {
				// Aggregate stats into the main Artist.Stats map
				artistStats := model.ArtistStats{
					SongCount:  int(stat["m"]),
					AlbumCount: int(stat["a"]),
					Size:       stat["s"],
				}

				// Store total stats into the main attributes
				if key == "total" {
					a.Size += artistStats.Size
					a.SongCount += artistStats.SongCount
					a.AlbumCount += artistStats.AlbumCount
				}

				role := model.RoleFromString(key)
				if role == model.RoleInvalid {
					continue
				}

				current := a.Stats[role]
				current.Size += artistStats.Size
				current.SongCount += artistStats.SongCount
				current.AlbumCount += artistStats.AlbumCount
				a.Stats[role] = current
			}
		}
	}

	a.Artist.SimilarArtists = nil
	if a.SimilarArtists == "" {
		return nil
	}
	var sa []dbSimilarArtist
	if err := json.Unmarshal([]byte(a.SimilarArtists), &sa); err != nil {
		return fmt.Errorf("parsing similar artists from db: %w", err)
	}
	for _, s := range sa {
		a.Artist.SimilarArtists = append(a.Artist.SimilarArtists, model.Artist{
			ID:   s.ID,
			Name: s.Name,
		})
	}
	return nil
}

func (a *dbArtist) PostValues(m map[SQL]any) error {
	sa := make([]dbSimilarArtist, 0)
	for _, s := range a.Artist.SimilarArtists {
		sa = append(sa, dbSimilarArtist{ID: s.ID, Name: s.Name})
	}
	similarArtists, err := json.Marshal(sa)
	if err != nil {
		return fmt.Errorf("marshalling similar artists: %w", err)
	}
	m["similar_artists"] = string(similarArtists)
	// When adding a derived column here, also add it to the scanner's artist Put column list
	// in phase_1_folders.go, or rescans will never update it (how search_normalized went stale).
	m["full_text"] = formatFullText(a.Name, a.SortArtistName)
	m["search_normalized"] = str.NormalizeForFTS(a.Name)
	return nil
}

func newArtistRepository(db DBTX, artwork model.ArtworkRepository) model.ArtistRepository {
	r := newRepository[model.Artist](db, "artist", tableConfig{
		filters: map[string]filterFunc{
			"id":         idFilter("artist"),
			"name":       fullTextFilter("artist", "mbz_artist_id"),
			"starred":    annotationBoolFilter("starred"),
			"has_rating": annotationBoolFilter("rating"),
			"role":       roleFilter,
			"missing":    booleanFilter,
			"library_id": artistLibraryIdFilter,
		},
		sorts: map[string]SQL{ //nolint:gosec
			"name":        "order_artist_name",
			"starred_at":  "starred, starred_at",
			"rated_at":    "rating, rated_at",
			"song_count":  "stats->>'total'->>'m'",
			"album_count": "stats->>'total'->>'a'",
			"size":        "stats->>'total'->>'s'",

			// Stats by credits that are currently available
			"maincredit_song_count":  "sum(stats->>'maincredit'->>'m')",
			"maincredit_album_count": "sum(stats->>'maincredit'->>'a')",
			"maincredit_size":        "sum(stats->>'maincredit'->>'s')",
		},
	})
	return &artistRepository{r, annotations{r}, artwork, utils.ParseIndexGroups(conf.Server().IndexGroups)}
}

func roleFilter(_ SQL, role any) Sqlizer {
	if role, ok := role.(string); ok {
		if safe, ok := sanitizeArtistStatsRole(role); ok && safe != "total" {
			if path, err := JSONPath(safe, "m"); err == nil {
				return Expr("JSON_EXTRACT(library_artist.stats, " + path + ") IS NOT NULL")
			}
		}
	}
	return Eq{"1": 2}
}

// sanitizeArtistStatsRole allowlists values interpolated into JSON paths for artist
// stats (filter and sort). "total" is the aggregate key stored by the scanner.
// Unknown values must not reach SQL string concatenation.
func sanitizeArtistStatsRole(role string) (string, bool) {
	if role == "" || role == "total" {
		return "total", true
	}
	if _, ok := model.AllRoles[role]; ok {
		return role, true
	}
	return "", false
}

// artistLibraryIdFilter filters artists based on library access through the library_artist table
func artistLibraryIdFilter(_ SQL, value any) Sqlizer {
	return Eq{"library_artist.library_id": value}
}

func (r *artistRepository) applyLibraryFilterToArtistQuery(ctx context.Context, query SelectBuilder) SelectBuilder {
	return applyArtistLibraryFilter(*loggedUser(ctx), query)
}

func applyArtistLibraryFilter(user model.User, query SelectBuilder) SelectBuilder {
	query = query.Join("library_artist on library_artist.artist_id = artist.id")
	if user.ID != invalidUserId && !user.IsAdmin {
		query = query.Join("user_library on user_library.library_id = library_artist.library_id AND user_library.user_id = ?", user.ID)
	}
	return query
}

func (r *artistRepository) selectArtist(ctx context.Context, options ...model.QueryOptions) SelectBuilder {
	// Stats Format: {"1": {"albumartist": {"m": 10, "a": 5, "s": 1024}, "artist": {...}}, "2": {...}}
	query := r.newSelect(ctx, options...).Columns("artist.*",
		"JSON_GROUP_OBJECT(library_artist.library_id, JSONB(library_artist.stats)) as library_stats_json")

	query = r.applyLibraryFilterToArtistQuery(ctx, query)
	query = query.GroupBy("artist.id")
	return r.withAnnotation(ctx, query, "artist.id")
}

func (r *artistRepository) CountAll(ctx context.Context, options ...model.QueryOptions) (int64, error) {
	query := r.newSelect(ctx)
	query = r.applyLibraryFilterToArtistQuery(ctx, query)
	// Only the annotation join is gated; the library_artist join above (and its count(distinct))
	// must stay, since an artist can span multiple libraries.
	if filtersNeedAnnotation(r.applyFilters(query, options...)) {
		query = r.withAnnotation(ctx, query, "artist.id")
	}
	return r.count(ctx, query, options...)
}

// Exists checks if an artist with the given ID exists in the database and is accessible by the current user.
func (r *artistRepository) Exists(ctx context.Context, id string) (bool, error) {
	// Create a query using the same library filtering logic as selectArtist()
	query := r.newSelect(ctx).Columns("count(distinct artist.id) as exist").Where(Eq{"artist.id": id})
	query = r.applyLibraryFilterToArtistQuery(ctx, query)

	n, err := r.queryValue[int64](ctx, query)
	return n > 0, err
}

func (r *artistRepository) Put(ctx context.Context, a *model.Artist, colsToUpdate ...string) error {
	dba := &dbArtist{Artist: a}
	dba.CreatedAt = new(time.Now())
	dba.UpdatedAt = dba.CreatedAt
	_, err := r.put(ctx, dba.ID, dba, colsToUpdate...)
	return err
}

func (r *artistRepository) UpdateExternalInfo(ctx context.Context, a *model.Artist) error {
	dba := &dbArtist{Artist: a}
	_, err := r.put(ctx, a.ID, dba,
		"biography", "small_image_url", "medium_image_url", "large_image_url",
		"similar_artists", "external_url", "external_info_updated_at")
	return err
}

func (r *artistRepository) Get(ctx context.Context, id string) (*model.Artist, error) {
	sel := r.selectArtist(ctx).Where(Eq{"artist.id": id})
	res, err := r.queryModels[dbArtist](ctx, sel)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 {
		return nil, model.ErrNotFound
	}
	r.hydrateArtwork(ctx, res)
	return &res[0], nil
}

func (r *artistRepository) GetAll(ctx context.Context, options ...model.QueryOptions) (model.Artists, error) {
	sel := r.selectArtist(ctx, options...)
	res, err := r.queryModels[dbArtist](ctx, sel)
	if err != nil {
		return nil, err
	}
	r.hydrateArtwork(ctx, res)
	return res, err
}

func artistSongCount(role SQL) SQL {
	return "coalesce(sum(json_extract(library_artist.stats, '$." + role + ".m')), 0)"
}

// artistAlbumCount excludes the placeholder albums the scanner counts for tracks without an album tag.
func artistAlbumCount(role SQL) SQL {
	return namedAlbumCount("coalesce(json_extract(library_artist.stats, '$." + role + ".a'), 0)")
}

func namedAlbumCount(count SQL) SQL {
	return "sum(max(0, " + count + " - coalesce(unnamed.n, 0)))"
}

const unnamedAlbumsJoin SQL = "unnamed ON unnamed.artist_id = library_artist.artist_id AND unnamed.library_id = library_artist.library_id"

func (q artistQuery) withUnnamedAlbums(sq SelectBuilder) SelectBuilder {
	unnamed := Select("aa.artist_id", "a.library_id", "count(DISTINCT a.id) AS n").
		From("album a").
		Where(Eq{"a.name": consts.UnknownAlbum}).
		GroupBy("aa.artist_id", "a.library_id")
	if q.statsKey() == "" {
		// Album-only credits must not subtract a release from a count based on track credits.
		unnamed = unnamed.Join("media_file mf ON mf.album_id = a.id").
			Join("media_file_artists aa ON aa.media_file_id = mf.id")
	} else {
		unnamed = unnamed.Join("album_artists aa ON aa.album_id = a.id")
	}
	if len(q.roles) > 0 {
		roles := Or{Eq{"aa.role": q.roles}}
		if q.unfiltered != nil {
			roles = append(roles, Expr("aa.artist_id IN unfiltered"))
		}
		unnamed = unnamed.Where(roles)
	}
	if match, ok := q.Expression.(criteria.Is); ok && q.Limit == 0 {
		if id, ok := match["id"].(string); ok {
			unnamed = unnamed.Where(Eq{"aa.artist_id": id})
		}
	}
	return sq.With("unnamed AS MATERIALIZED (?)", unnamed).LeftJoin(unnamedAlbumsJoin)
}

func (q artistQuery) filter(sq SelectBuilder) (SelectBuilder, error) {
	if !q.names("artistsongcount") && !q.names("artistalbumcount") {
		return whereCriteria(sq, q.smartPlaylistCriteria, nil)
	}
	// Keep mixed OR expressions intact when a predicate depends on a group total.
	if !q.names("missing") {
		sq = sq.Where(Eq{"artist.missing": false})
	}
	cond, err := q.where()
	return sq.Having(cond), err
}

func (r *artistRepository) GetAllByCriteria(ctx context.Context, c criteria.Criteria, include model.ArtistFields) (model.Artists, error) {
	q, err := r.artistQuery(ctx, c)
	if err != nil {
		return nil, err
	}
	fields := q.OrderByFields()
	base, err := q.orderPage(q.base, fields)
	if err != nil {
		return nil, err
	}
	sq, err := q.filter(base)
	if err != nil {
		return nil, err
	}
	byAlbumCount := q.names("artistalbumcount") || slices.ContainsFunc(fields, func(f criteria.SortField) bool { return f.Field == "artistalbumcount" })
	if c.Limit > 0 {
		if byAlbumCount {
			sq = sq.LeftJoin(unnamedAlbumsJoin)
		}
		// Load full rows only for the page, preserving its order and library scope.
		page := sq.Columns("artist.rowid").Limit(uint64(c.Limit)).Offset(uint64(c.Offset))
		sq = base.Where(Expr("artist.rowid IN (?)", page))
	}
	sq = q.withRoleScope(sq)
	if byAlbumCount || include.AlbumCount {
		sq = q.withUnnamedAlbums(sq)
	}
	if include.AlbumCount {
		sq = sq.Columns(q.entity.fields["artistalbumcount"].expr + " AS album_count")
	}
	if include.SongCount {
		sq = sq.Columns(q.entity.fields["artistsongcount"].expr + " AS song_count")
	}
	if include.Libraries {
		sq = sq.Join("library ON library.id = library_artist.library_id").
			Columns("json_group_array(json_object('id', library.id, 'name', library.name) ORDER BY library.id) AS libraries_json")
	}
	if include.Roles {
		// PostScan would otherwise add the per-library totals to the SQL sums a second time.
		sq = sq.Columns("json_group_object(library_artist.library_id, jsonb_remove(library_artist.stats, '$.total', '$.maincredit')) AS library_stats_json")
	}
	return r.queryModels[dbArtist](ctx, sq.Columns("artist.*"))
}

func (r *artistRepository) CountByCriteria(ctx context.Context, c criteria.Criteria) (int64, error) {
	q, err := r.artistQuery(ctx, c)
	if err != nil {
		return 0, err
	}
	sq, err := q.filter(q.base)
	if err != nil {
		return 0, err
	}
	sq = q.withRoleScope(sq)
	if q.names("artistalbumcount") {
		sq = q.withUnnamedAlbums(sq)
	}
	return r.queryValue[int64](ctx, Expr("SELECT count(*) FROM (?)", sq.Columns("artist.id")))
}

// getAllIDs returns just the artist IDs for the same row set as GetAll, skipping the
// heavy stats columns and JSON post-processing.
func (r *artistRepository) getAllIDs(ctx context.Context, options ...model.QueryOptions) ([]string, error) {
	sq := r.applyLibraryFilterToArtistQuery(ctx, r.newSelect(ctx, options...).Columns("artist.id")).GroupBy("artist.id")
	if filtersNeedAnnotation(sq) {
		sq = r.withAnnotation(ctx, sq, "artist.id")
	}
	return sq.Column[string](ctx, r.db)
}

// hydrateArtwork fills each artist's ImageHash/ImageAbsent from one batched item_artwork lookup.
func (r *artistRepository) hydrateArtwork(ctx context.Context, artists model.Artists) {
	hydrateItems(ctx, r.artwork, model.KindArtistArtwork, artists,
		func(a *model.Artist) (string, *model.ItemImage) { return a.ID, &a.ItemImage })
}

func (r *artistRepository) GetCursor(ctx context.Context, options ...model.QueryOptions) (model.ArtistCursor, error) {
	getAll := r.GetAll
	if len(options) > 0 && options[0].Filters != nil {
		// Filters on library_artist also scope the stats aggregated over its rows, so chunks keep them.
		filters := options[0].Filters
		getAll = func(ctx context.Context, opts ...model.QueryOptions) (model.Artists, error) {
			return r.GetAll(ctx, opts[0].Where(filters))
		}
	}
	return r.cursorByIDs(ctx, options, r.getAllIDs, getAll)
}

func (r *artistRepository) getIndexKey(a model.Artist) string {
	source := a.OrderArtistName
	if conf.Server().PreferSortTags {
		source = cmp.Or(a.SortArtistName, a.OrderArtistName)
	}
	name := strings.ToLower(source)
	for k, v := range r.indexGroups {
		if strings.HasPrefix(name, strings.ToLower(k)) {
			return v
		}
	}
	return "#"
}

// GetIndex returns a list of artists grouped by the first letter of their name, or by the index group if configured.
// It can filter by roles and libraries, and optionally include artists that are missing (i.e., have no albums).
// TODO Cache the index (recalculate at scan time)
func (r *artistRepository) GetIndex(ctx context.Context, includeMissing bool, libraryIds []int, roles ...model.Role) (model.ArtistIndexes, error) {
	// Validate library IDs. If no library IDs are provided, return an empty index.
	if len(libraryIds) == 0 {
		return nil, nil
	}

	options := model.QueryOptions{Sort: "name"}
	if len(roles) > 0 {
		roleFilters := slice.Map(roles, func(r model.Role) Sqlizer {
			return roleFilter("role", r.String())
		})
		options.Filters = Or(roleFilters)
	}
	if !includeMissing {
		options = options.Where(Eq{"artist.missing": false})
	}
	options = options.Where(artistLibraryIdFilter("library_id", libraryIds))

	artists, err := r.GetAll(ctx, options)
	if err != nil {
		return nil, err
	}

	var result model.ArtistIndexes
	for k, v := range slice.Group(artists, r.getIndexKey) {
		result = append(result, model.ArtistIndex{ID: k, Artists: v})
	}
	slices.SortFunc(result, func(a, b model.ArtistIndex) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return result, nil
}

func (r *artistRepository) purgeEmpty(ctx context.Context) error {
	orphanFilter := Expr("id not in (select artist_id from album_artists)")

	// Collect uploaded image filenames before deleting
	sel := Select("uploaded_image").From(r.tableName).
		Where(orphanFilter).
		Where(Expr("uploaded_image != ''"))
	imageFiles, err := sel.Column[string](ctx, r.db)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return fmt.Errorf("collecting artist images for cleanup: %w", err)
	}

	// Delete orphan artists
	del := Delete(r.tableName).Where(orphanFilter)
	c, err := r.executeSQL(ctx, del)
	if err != nil {
		return fmt.Errorf("purging empty artists: %w", err)
	}
	if c > 0 {
		log.Debug(ctx, "Purged empty artists", "totalDeleted", c)
	}

	if len(imageFiles) == 0 {
		return nil
	}

	// Best-effort cleanup of uploaded image files
	log.Debug(ctx, "Cleaning up artist images", "totalImages", len(imageFiles))
	for _, filename := range imageFiles {
		path := model.UploadedImagePath(consts.EntityArtist, filename)
		if path == "" {
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			log.Warn(ctx, "Failed to remove artist image during GC", "path", path, err)
		}
	}
	return nil
}

// markOrphansMissing flags as missing any non-missing artist with no library_artist row, keeping the
// search fast-path's `missing = false` filter correct (see searchCfg). Called wherever such a row can
// be dropped: RefreshStats cleanup and library deletion cascade.
func (r *artistRepository) markOrphansMissing(ctx context.Context) error {
	_, err := r.executeSQL(ctx, Expr(
		"update artist set missing = true where missing = false "+
			"and not exists (select 1 from library_artist where library_artist.artist_id = artist.id)"))
	if err != nil {
		return fmt.Errorf("marking orphaned artists missing: %w", err)
	}
	return nil
}

// markMissing marks artists as missing if all their albums are missing.
func (r *artistRepository) markMissing(ctx context.Context) error {
	q := Expr(`
with artists_with_non_missing_albums as (
    select distinct aa.artist_id
    from album_artists aa
    join album a on aa.album_id = a.id
    where a.missing = false
)
update artist
set missing = (artist.id not in (select artist_id from artists_with_non_missing_albums));
        `)
	_, err := r.executeSQL(ctx, q)
	if err != nil {
		return fmt.Errorf("marking missing artists: %w", err)
	}
	return nil
}

// RefreshPlayCounts updates the play count and last play date annotations for all artists, based
// on the media files associated with them.
func (r *artistRepository) RefreshPlayCounts(ctx context.Context) (int64, error) {
	query := Expr(`
with play_counts as (
    select user_id, atom as artist_id, sum(play_count) as total_play_count, max(play_date) as last_play_date
    from media_file
    join annotation on item_id = media_file.id
    left join json_tree(participants, '$.artist') as jt
    where atom is not null and key = 'id'
    group by user_id, atom
)
insert into annotation (user_id, item_id, item_type, play_count, play_date)
select user_id, artist_id, 'artist', total_play_count, last_play_date
from play_counts
where total_play_count > 0
on conflict (user_id, item_id, item_type) do update
    set play_count = excluded.play_count,
        play_date  = excluded.play_date;
`)
	return r.executeSQL(ctx, query)
}

// RefreshStats recalculates the per-library stats in library_artist, in batches, for the artists updated
// after the oldest library scan time, or for every artist when allArtists is true.
func (r *artistRepository) RefreshStats(ctx context.Context, allArtists bool) (int64, error) {
	var allTouchedArtistIDs []string
	var err error
	if allArtists {
		// Refresh stats for all artists
		sq := Select("DISTINCT id").From("artist").Where(NotEq{"id": ""})
		if allTouchedArtistIDs, err = sq.Column[string](ctx, r.db); err != nil {
			return 0, fmt.Errorf("fetching all artist IDs: %w", err)
		}
		log.Debug(ctx, "RefreshStats: Refreshing all artists.", "count", len(allTouchedArtistIDs))
	} else {
		// Only refresh artists with updated timestamps
		sq := Select("DISTINCT id").From("artist").
			Where(Expr("updated_at > " + lastScanOrNever("(SELECT last_scan_at FROM library ORDER BY last_scan_at ASC LIMIT 1)")))
		if allTouchedArtistIDs, err = sq.Column[string](ctx, r.db); err != nil {
			return 0, fmt.Errorf("fetching touched artist IDs: %w", err)
		}
		log.Debug(ctx, "RefreshStats: Refreshing touched artists.", "count", len(allTouchedArtistIDs))
	}

	if len(allTouchedArtistIDs) == 0 {
		log.Debug(ctx, "RefreshStats: No artists to update.")
		return 0, nil
	}

	// Each "?" in the IN clauses takes the batch's artist IDs.
	// This now calculates per-library statistics and stores them in library_artist.stats
	const batchUpdateStatsSQL SQL = `
    WITH artist_role_counters AS (
        SELECT mfa.artist_id,
               mf.library_id,
               mfa.role,
               count(DISTINCT mf.album_id) AS album_count,
               count(DISTINCT mf.id) AS count,
               sum(mf.size) AS size
        FROM media_file_artists mfa
        JOIN media_file mf ON mfa.media_file_id = mf.id
        WHERE mfa.artist_id IN (?) -- Will replace with actual placeholders
        GROUP BY mfa.artist_id, mf.library_id, mfa.role
    ),
    artist_total_counters AS (
        SELECT mfa.artist_id,
               mf.library_id,
               'total' AS role,
               count(DISTINCT mf.album_id) AS album_count,
               count(DISTINCT mf.id) AS count,
               sum(mf.size) AS size
        FROM media_file_artists mfa
        JOIN media_file mf ON mfa.media_file_id = mf.id
        WHERE mfa.artist_id IN (?) -- Will replace with actual placeholders
        GROUP BY mfa.artist_id, mf.library_id
    ),
    artist_participant_counter AS (
        SELECT mfa.artist_id,
               mf.library_id,
               'maincredit' AS role,
               count(DISTINCT mf.album_id) AS album_count,
               count(DISTINCT mf.id) AS count,
               sum(mf.size) AS size
        FROM media_file_artists mfa
        JOIN media_file mf ON mfa.media_file_id = mf.id
        WHERE mfa.artist_id IN (?) -- Will replace with actual placeholders
        AND mfa.role IN ('albumartist', 'artist')
        GROUP BY mfa.artist_id, mf.library_id
    ),
    combined_counters AS (
        SELECT artist_id, library_id, role, album_count, count, size FROM artist_role_counters
        UNION ALL
        SELECT artist_id, library_id, role, album_count, count, size FROM artist_total_counters
        UNION ALL
        SELECT artist_id, library_id, role, album_count, count, size FROM artist_participant_counter
    ),
    library_artist_counters AS (
        SELECT artist_id,
               library_id,
               json_group_object(
                       role,
                       json_object('a', album_count, 'm', count, 's', size)
               ) AS counters
        FROM combined_counters
        GROUP BY artist_id, library_id
    )
    UPDATE library_artist
    SET stats = coalesce((SELECT counters FROM library_artist_counters lac
                         WHERE lac.artist_id = library_artist.artist_id
                         AND lac.library_id = library_artist.library_id), '{}')
    WHERE library_artist.artist_id IN (?);`

	var totalRowsAffected int64 = 0
	const batchSize = 1000

	batchCounter := 0
	for artistIDBatch := range slice.CollectChunks(slices.Values(allTouchedArtistIDs), batchSize) {
		batchCounter++
		log.Trace(ctx, "RefreshStats: Processing batch", "batchNum", batchCounter, "batchSize", len(artistIDBatch))

		ids := List(artistIDBatch)
		rowsAffected, err := r.executeSQL(ctx, Expr(batchUpdateStatsSQL, ids, ids, ids, ids))
		if err != nil {
			return totalRowsAffected, fmt.Errorf("executing batch update for artist stats (batch %d): %w", batchCounter, err)
		}
		totalRowsAffected += rowsAffected
	}

	// Remove library_artist entries for artists that no longer have any content in a library.
	cleanupSQL := Delete("library_artist").Where(Expr("stats = '{}'"))
	cleanupRows, err := r.executeSQL(ctx, cleanupSQL)
	if err != nil {
		log.Warn(ctx, "Failed to cleanup empty library_artist entries", err)
	} else {
		if cleanupRows > 0 {
			log.Debug(ctx, "Cleaned up empty library_artist entries", "rowsDeleted", cleanupRows)
		}
		// Reconcile orphans whenever the cleanup removed rows, and on a full refresh so a full scan
		// also heals any left by older versions.
		if cleanupRows > 0 || allArtists {
			if err := r.markOrphansMissing(ctx); err != nil {
				log.Warn(ctx, "Failed to mark orphaned artists missing after library_artist cleanup", err)
			}
		}
	}

	log.Debug(ctx, "RefreshStats: Successfully updated stats.", "totalArtistsProcessed", len(allTouchedArtistIDs), "totalDBRowsAffected", totalRowsAffected)
	return totalRowsAffected, nil
}

// searchCfg builds the per-search config. scope is the set of library IDs the search must
// restrict artists to, or nil to skip the filter (fast-path). See [artistRepository.searchScope].
func (r *artistRepository) searchCfg(scope []int) searchConfig {
	return searchConfig{
		// Natural order for artists is more performant by ID, due to GROUP BY clause in selectArtist
		NaturalOrder: "artist.id",
		OrderBy:      []SQL{"sum(json_extract(stats, '$.total.m')) desc", "name"},
		MBIDFields:   []SQL{"mbz_artist_id"},
		// scope==nil is the fast-path: no filter (and orphans must not exist — see markOrphansMissing).
		// Otherwise the join-free [artistLibraryFilter].
		LibraryFilter: func(query SelectBuilder) SelectBuilder {
			if scope == nil {
				return query
			}
			return query.Where(artistLibraryFilter(scope))
		},
	}
}

// artistLibraryFilter restricts artists to the given libraries via a correlated EXISTS over the
// library_artist junction, staying join-free so it can scope the join-free search Phase 1 (a JOIN
// would fan out rowids and corrupt offset pagination). The inner LIMIT 1 is load-bearing: it stops
// SQLite from flattening the EXISTS back into a fan-out join, while still using the
// (library_id, artist_id) UNIQUE autoindex.
func artistLibraryFilter(libraryIDs []int) Sqlizer {
	if len(libraryIDs) == 0 {
		return Eq{"1": 2} // match nothing, without a degenerate `IN ()` subquery
	}
	sub := Select("1").From("library_artist").
		Where(And{
			Expr("library_artist.artist_id = artist.id"),
			Eq{"library_artist.library_id": libraryIDs},
		}).Limit(1)
	return Expr("EXISTS (?)", sub)
}

func (r *artistRepository) Search(ctx context.Context, q string, options ...model.QueryOptions) (model.Artists, error) {
	var opts model.QueryOptions
	if len(options) > 0 {
		opts = options[0]
	}
	// Artists have no library_id column, so the library_id filter callers pass (same as albums/songs)
	// can't be applied directly: consume it as the search scope.
	scope := r.searchScope(ctx, opts.Filters)
	if isLibraryIDFilter(opts.Filters) {
		opts.Filters = nil
	}
	sq := r.selectArtist(ctx, opts)
	if scope != nil {
		// Scopes the full SELECT (LIKE and MBID have no Phase 1) and narrows the library_artist join,
		// so stats and the LIKE ranking cover only the scoped libraries.
		sq = sq.Where(artistLibraryIdFilter("library_id", scope))
	}
	artists, err := r.doSearch[dbArtist](ctx, sq, q, r.searchCfg(scope), opts)
	if err != nil {
		return nil, fmt.Errorf("searching artist %q: %w", q, err)
	}
	r.hydrateArtwork(ctx, artists)
	return artists, nil
}

// searchScope returns the requested libraries (default: the user's visible ones), or nil to skip
// the O(offset) filter when that scope already covers every library that exists.
func (r *artistRepository) searchScope(ctx context.Context, filter Sqlizer) []int {
	requested := r.requestedLibraryIDs(filter)
	visible, err := r.visibleLibraryIDs(ctx)
	if err != nil {
		return requested // fail safe: narrow to the request rather than widen
	}
	if requested == nil {
		requested = visible
	}
	// Compare by membership, not length: the requested IDs may contain duplicates.
	requestedSet := slice.ToSet(requested)
	coversVisible := !slices.ContainsFunc(visible, func(id int) bool { _, ok := requestedSet[id]; return !ok })
	if coversVisible && r.userSeesAllLibraries(ctx, visible) {
		return nil
	}
	return requested
}

// requestedLibraryIDs extracts the []int from an Eq{"library_id": ids} filter, or nil if filter is
// not that shape.
func (r *artistRepository) requestedLibraryIDs(filter Sqlizer) []int {
	eq, ok := filter.(Eq)
	if !ok {
		return nil
	}
	ids, _ := eq["library_id"].([]int)
	return ids
}

// isLibraryIDFilter reports whether the filter is an Eq carrying a library_id key, so Search can
// consume it before it reaches the bare artist table (which has no library_id column).
func isLibraryIDFilter(filter Sqlizer) bool {
	eq, ok := filter.(Eq)
	if !ok {
		return false
	}
	_, ok = eq["library_id"]
	return ok
}

func (r *artistRepository) Count(ctx context.Context, options ...rest.QueryOptions) (int64, error) {
	return r.CountAll(ctx, r.parseRestOptions(ctx, options...))
}

func (r *artistRepository) Read(ctx context.Context, id string) (*model.Artist, error) {
	return r.Get(ctx, id)
}

// sortMappingsForRole copies the shared mappings so a role-specific sort never leaks into them.
// Anything sanitizeArtistStatsRole rejects falls back to the "total" aggregate.
func (r *artistRepository) sortMappingsForRole(options ...rest.QueryOptions) map[string]SQL {
	var role SQL = "total"
	if len(options) > 0 {
		if v, ok := options[0].Filters["role"].(string); ok {
			if safe, ok := sanitizeArtistStatsRole(v); ok {
				// The role sits inside a quoted JSON key, so Ident's charset keeps it from closing the quote.
				if key, err := Ident(safe); err == nil {
					role = key
				}
			}
		}
	}
	mappings := maps.Clone(r.sortMappings)
	mappings["song_count"] = "sum(stats->>'" + role + "'->>'m')"
	mappings["album_count"] = "sum(stats->>'" + role + "'->>'a')"
	mappings["size"] = "sum(stats->>'" + role + "'->>'s')"
	return mappings
}

func (r *artistRepository) ReadAll(ctx context.Context, options ...rest.QueryOptions) ([]model.Artist, error) {
	scoped := *r
	scoped.sortMappings = r.sortMappingsForRole(options...)
	return scoped.GetAll(ctx, scoped.parseRestOptions(ctx, options...))
}

var _ model.ArtistRepository = (*artistRepository)(nil)
var _ rest.Repository[model.Artist] = (*artistRepository)(nil)
