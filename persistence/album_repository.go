package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/deluan/rest"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/str"
)

type albumRepository struct {
	sqlRepository
	annotations
	artwork model.ArtworkRepository
}

type dbAlbum struct {
	*model.Album
	Discs        string `db:",readonly" json:"discs"`
	Participants string `db:",readonly" json:"-"`
	Tags         string `db:",readonly" json:"-"`
	FolderIDs    string `db:",readonly" json:"-"`
}

func (a dbAlbum) toModel() *model.Album { return a.Album }

func (a *dbAlbum) PostScan() error {
	var err error
	if a.Discs != "" {
		if err = json.Unmarshal([]byte(a.Discs), &a.Album.Discs); err != nil {
			return fmt.Errorf("parsing album discs from db: %w", err)
		}
	}
	a.Album.Participants, err = unmarshalParticipants(a.Participants)
	if err != nil {
		return fmt.Errorf("parsing album from db: %w", err)
	}
	if a.Tags != "" {
		a.Album.Tags, err = unmarshalTags(a.Tags)
		if err != nil {
			return fmt.Errorf("parsing album from db: %w", err)
		}
		a.Genre, a.Genres = a.Album.Tags.ToGenres()
	}
	if a.FolderIDs != "" {
		var ids []string
		if err = json.Unmarshal([]byte(a.FolderIDs), &ids); err != nil {
			return fmt.Errorf("parsing album folder_ids from db: %w", err)
		}
		a.Album.FolderIDs = ids
	}
	return nil
}

func (a *dbAlbum) PostValues(args map[SQL]any) error {
	fullText := []string{a.Name, a.SortAlbumName, a.AlbumArtist}
	participantNames := a.Album.Participants.AllNames()
	fullText = append(fullText, participantNames...)
	fullText = append(fullText, slices.Collect(maps.Values(a.Album.Discs))...)
	fullText = append(fullText, a.Album.Tags[model.TagAlbumVersion]...)
	fullText = append(fullText, a.Album.Tags[model.TagCatalogNumber]...)
	args["full_text"] = formatFullText(fullText...)
	args["search_participants"] = strings.Join(participantNames, " ")
	args["search_normalized"] = str.NormalizeForFTS(a.Name, a.AlbumArtist)

	var err error
	if args["tags"], err = marshalTags(a.Album.Tags); err != nil {
		return err
	}
	if args["participants"], err = marshalParticipants(a.Album.Participants); err != nil {
		return err
	}

	folderIDs, err := json.Marshal(a.Album.FolderIDs)
	if err != nil {
		return fmt.Errorf("marshalling album folder_ids: %w", err)
	}
	args["folder_ids"] = string(folderIDs)

	b, err := json.Marshal(a.Album.Discs)
	if err != nil {
		return fmt.Errorf("marshalling album discs: %w", err)
	}
	args["discs"] = string(b)
	return nil
}

func newAlbumRepository(db DBTX, artwork model.ArtworkRepository) model.AlbumRepository {
	r := newRepository[model.Album](db, "album", tableConfig{
		filters: albumRestFilters(),
		sorts:   albumSorts(),
	})
	return &albumRepository{r, annotations{r}, artwork}
}

// albumSorts is shared by the album list and the album criteria sorts, and built per call since some entries
// read the config.
func albumSorts() map[string]SQL {
	return map[string]SQL{
		"name":         "order_album_name, order_album_artist_name",
		"artist":       "compilation, order_album_artist_name, order_album_name",
		"album_artist": "compilation, order_album_artist_name, order_album_name",
		// TODO Rename this to just year (or date)
		"max_year":       "coalesce(nullif(original_date,''), cast(max_year as text)), release_date, " + naturalSort("album.name"),
		"release_date":   "coalesce(nullif(release_date,''), nullif(date,''), cast(max_year as text)), " + naturalSort("album.name"),
		"random":         "random",
		"recently_added": recentlyAddedSort("album"),
		"starred_at":     "starred, starred_at",
		"rated_at":       "rating, rated_at",
	}
}

var albumRestFilters = sync.OnceValue(func() map[string]filterFunc {
	filters := map[string]filterFunc{
		"id":              idFilter("album"),
		"name":            fullTextFilter("album", "mbz_album_id", "mbz_release_group_id"),
		"compilation":     booleanFilter,
		"artist_id":       artistFilter,
		"year":            yearFilter,
		"recently_played": recentlyPlayedFilter,
		"starred":         annotationBoolFilter("starred"),
		"has_rating":      annotationBoolFilter("rating"),
		"played":          annotationBoolFilter("play_count"),
		"missing":         booleanFilter,
		"genre_id":        genreFilter(AlbumFilters),
		"role_total_id":   allRolesFilter,
		"library_id":      libraryIdFilter,
	}
	// Add all album tags as filters
	for tag := range model.AlbumLevelTags() {
		filters[string(tag)] = tagIDFilter(string(tag))
	}

	for role := range model.AllRoles {
		filters["role_"+role+"_id"] = artistRoleFilter
	}

	return filters
})

func recentlyPlayedFilter(SQL, any) Sqlizer {
	return Gt{"play_count": 0}
}

func yearFilter(_ SQL, value any) Sqlizer {
	return Or{
		And{
			Gt{"min_year": 0},
			LtOrEq{"min_year": value},
			GtOrEq{"max_year": value},
		},
		Eq{"max_year": value},
	}
}

func artistFilter(_ SQL, value any) Sqlizer {
	return AlbumFilters.ByArtistIDs(restValues(value), model.RoleAlbumArtist, model.RoleArtist)
}

func artistRoleFilter(name SQL, value any) Sqlizer {
	roleName := strings.TrimSuffix(strings.TrimPrefix(string(name), "role_"), "_id")

	// Check if the role name is valid. If not, return an invalid filter
	role, ok := model.AllRoles[roleName]
	if !ok {
		return Gt{"": nil}
	}
	return AlbumFilters.ByArtistIDs(restValues(value), role)
}

func allRolesFilter(_ SQL, value any) Sqlizer {
	return AlbumFilters.ByArtistIDs(restValues(value))
}

func (r *albumRepository) CountAll(ctx context.Context, options ...model.QueryOptions) (int64, error) {
	query := r.newSelect(ctx)
	query = r.applyLibraryFilter(ctx, query)
	if filtersNeedAnnotation(r.applyFilters(query, options...)) {
		query = r.withAnnotation(ctx, query, "album.id")
	}
	return r.count(ctx, query, options...)
}

func (r *albumRepository) Exists(ctx context.Context, id string) (bool, error) {
	// The exists() helper applies no library filter, so it would report rows the caller cannot see.
	c, err := r.count(ctx, r.applyLibraryFilter(ctx, r.newSelect(ctx).Where(Eq{"album.id": id})))
	return c > 0, err
}

func (r *albumRepository) Put(ctx context.Context, al *model.Album) error {
	al.ImportedAt = time.Now()
	// The scanner saves a new album before its tracks, so there is no track created_at to aggregate yet.
	if al.CreatedAt.IsZero() {
		al.CreatedAt = al.ImportedAt
	}
	if al.BirthTime.IsZero() {
		al.BirthTime = al.CreatedAt
	}
	id, err := r.put(ctx, al.ID, &dbAlbum{Album: al})
	if err != nil {
		return err
	}
	al.ID = id
	if err := r.updateParticipants(ctx, al.ID, al.Participants); err != nil {
		return err
	}
	return r.updateTags(ctx, al.ID, al.Tags)
}

// TODO Move external metadata to a separated table

func (r *albumRepository) UpdateExternalInfo(ctx context.Context, al *model.Album) error {
	_, err := r.put(ctx, al.ID, &dbAlbum{Album: al}, "description", "small_image_url", "medium_image_url", "large_image_url", "external_url", "external_info_updated_at")
	return err
}

func (r *albumRepository) selectAlbum(ctx context.Context, options ...model.QueryOptions) SelectBuilder {
	return r.withAlbumColumns(ctx, r.applyLibraryFilter(ctx, r.newSelect(ctx, options...)))
}

func (r *albumRepository) withAlbumColumns(ctx context.Context, sq SelectBuilder) SelectBuilder {
	sq = sq.Columns("album.*", "library.path as library_path", "library.name as library_name").
		LeftJoin("library on album.library_id = library.id")
	return r.withAnnotation(ctx, sq, "album.id")
}

func (r *albumRepository) Get(ctx context.Context, id string) (*model.Album, error) {
	res, err := r.GetAll(ctx, model.QueryOptions{Filters: Eq{"album.id": id}})
	if err != nil {
		return nil, err
	}
	if len(res) == 0 {
		return nil, model.ErrNotFound
	}
	return &res[0], nil
}

func (r *albumRepository) GetAll(ctx context.Context, options ...model.QueryOptions) (model.Albums, error) {
	sq := r.selectAlbum(ctx, options...)
	albums, err := r.queryModels[dbAlbum](ctx, sq)
	if err != nil {
		return nil, err
	}
	r.hydrateArtwork(ctx, albums)
	return albums, nil
}

func (r *albumRepository) GetAllByCriteria(ctx context.Context, c criteria.Criteria) (model.Albums, error) {
	cSQL := newSmartPlaylistCriteria(c, withCriteriaEntity(albumEntity), withSmartPlaylistOwner(*loggedUser(ctx)))
	sq, err := r.criteriaPage(ctx, cSQL)
	if err != nil {
		return nil, err
	}
	sq = r.withAlbumColumns(ctx, sq)
	albums, err := r.queryModels[dbAlbum](ctx, sq)
	if err != nil {
		return nil, err
	}
	r.hydrateArtwork(ctx, albums)
	return albums, nil
}

func (r *albumRepository) criteriaSet(ctx context.Context, c criteria.Criteria) (bucketSet, error) {
	return r.itemSet(ctx, newSmartPlaylistCriteria(c, withCriteriaEntity(albumEntity), withSmartPlaylistOwner(*loggedUser(ctx))))
}

func (r *albumRepository) CountByCriteria(ctx context.Context, c criteria.Criteria) (int64, error) {
	set, err := r.criteriaSet(ctx, c)
	if err != nil {
		return 0, err
	}
	return r.countSet(ctx, set)
}

func (r *albumRepository) BucketsByCriteria(ctx context.Context, c criteria.Criteria, req model.BucketRequest) (model.BucketPage, error) {
	return r.buckets(ctx, r.criteriaSet, c, req)
}

func (r *albumRepository) SectionsByCriteria(ctx context.Context, c criteria.Criteria, levels []model.BucketField) ([]model.Section, error) {
	set, err := r.criteriaSet(ctx, c)
	if err != nil {
		return nil, err
	}
	return r.sections(ctx, set, c, levels)
}

func (r *albumRepository) StatsByCriteria(ctx context.Context, c criteria.Criteria, fields []model.StatField) (map[string]model.FieldStats, error) {
	return r.stats(ctx, r.criteriaSet, c, fields)
}

func (r *albumRepository) hydrateArtwork(ctx context.Context, albums model.Albums) {
	hydrateItems(ctx, r.artwork, model.KindAlbumArtwork, albums,
		func(a *model.Album) (string, *model.ItemImage) { return a.ID, &a.ItemImage })
}

// getAllIDs returns the IDs of GetAll's row set, skipping its column projection and JSON decoding.
func (r *albumRepository) getAllIDs(ctx context.Context, options ...model.QueryOptions) ([]string, error) {
	sq := r.applyLibraryFilter(ctx, r.newSelect(ctx, options...).Columns("album.id"))
	if filtersNeedAnnotation(sq) {
		sq = r.withAnnotation(ctx, sq, "album.id")
	}
	return sq.Column[string](ctx, r.db)
}

// soleAlbumArtistFilter matches albums with exactly one album artist. The artist artwork
// resolver and the scanner's image-change enqueue must select the same albums.
var soleAlbumArtistFilter = Eq{"json_array_length(participants, '$.albumartist')": 1}

// SoleAlbumArtistFilter matches the albums where the given artist is the only album artist.
// Matches by album-artist participation, not the deprecated album_artist_id column.
func SoleAlbumArtistFilter(artistID string) Sqlizer {
	return And{AlbumFilters.ByArtistID(artistID, model.RoleAlbumArtist), soleAlbumArtistFilter}
}

// GetSoleAlbumArtistIDsInSubtrees matches albums by their own folder_ids, which is the resolver's
// notion of an album's folders.
func (r *albumRepository) GetSoleAlbumArtistIDsInSubtrees(ctx context.Context, lib model.Library, paths ...string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	ids := []string{}
	// Repeated IDs across chunks are fine: the queue upserts by PK.
	for chunk := range slices.Chunk(paths, subtreePathChunkSize) {
		inSubtree := Exists("json_each(album.folder_ids) je join folder on folder.id = je.value",
			folderSubtreeFilter(lib, chunk))
		// Sole album artist, so participants[0] is the only one.
		sq := Select("distinct json_extract(participants, '$.albumartist[0].id')").From("album").
			Where(And{soleAlbumArtistFilter, inSubtree})
		chunkIDs, err := sq.Column[string](ctx, r.db)
		if err != nil {
			return nil, err
		}
		ids = append(ids, chunkIDs...)
	}
	return ids, nil
}

func (r *albumRepository) GetCursor(ctx context.Context, options ...model.QueryOptions) (model.AlbumCursor, error) {
	return r.cursorByIDs(ctx, options, r.getAllIDs, r.GetAll)
}

func (r *albumRepository) GetYears(ctx context.Context, libraryIDs ...int) ([]int, error) {
	cond := And{Gt{"max_year": 0}, Eq{"missing": false}}
	if len(libraryIDs) > 0 {
		cond = append(cond, Eq{"library_id": libraryIDs})
	}
	sq := r.applyLibraryFilter(ctx, Select("distinct max_year").From("album").Where(cond).OrderBy("max_year"))
	years, err := sq.Column[int](ctx, r.db)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return nil, err
	}
	return years, nil
}

func (r *albumRepository) CopyAttributes(ctx context.Context, fromID, toID string, columns ...string) error {
	cols := make([]SQL, len(columns))
	for i, c := range columns {
		col, err := Ident(c)
		if err != nil {
			return err
		}
		cols[i] = col
	}
	from, err := r.queryOneMap(ctx, Select(cols...).From(r.tableName).Where(Eq{"id": fromID}))
	if err != nil {
		return fmt.Errorf("getting album to copy fields from: %w", err)
	}
	to := make(map[SQL]any)
	for _, col := range cols {
		v := from[string(col)]
		// A zero recently-added timestamp would propagate forward on every metadata-driven album ID change.
		if (col == "created_at" || col == "birth_time") && !v.Valid {
			continue
		}
		to[col] = v
	}
	if len(to) == 0 {
		return nil
	}
	_, err = r.executeSQL(ctx, Update(r.tableName).SetMap(to).Where(Eq{"id": toID}))
	return err
}

// Touch flags an album as being scanned by the scanner, but not necessarily updated.
// This is used for when missing tracks are detected for an album during scan.
func (r *albumRepository) Touch(ctx context.Context, ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	for ids := range slices.Chunk(ids, 200) {
		upd := Update(r.tableName).Set("imported_at", time.Now()).Where(Eq{"id": ids})
		c, err := r.executeSQL(ctx, upd)
		if err != nil {
			return fmt.Errorf("error touching albums: %w", err)
		}
		log.Debug(ctx, "Touching albums", "ids", ids, "updated", c)
	}
	return nil
}

// TouchByMissingFolder touches all albums that have missing folders
func (r *albumRepository) TouchByMissingFolder(ctx context.Context) (int64, error) {
	upd := Update(r.tableName).Set("imported_at", time.Now()).
		Where(And{
			NotEq{"folder_ids": nil},
			Expr("EXISTS (SELECT 1 FROM json_each(folder_ids) AS je JOIN main.folder AS f ON je.value = f.id WHERE f.missing = true)"),
		})
	c, err := r.executeSQL(ctx, upd)
	if err != nil {
		return 0, fmt.Errorf("error touching albums by missing folder: %w", err)
	}
	return c, nil
}

// GetTouchedAlbums returns all albums that were touched by the scanner for a given library, in the
// current library scan run.
// It does not need to load participants, as they are not used by the scanner.
func (r *albumRepository) GetTouchedAlbums(ctx context.Context, libID int) (model.AlbumCursor, error) {
	query := r.selectAlbum(ctx).
		Where(And{
			Eq{"library.id": libID},
			Expr("album.imported_at > " + lastScanOrNever("library.last_scan_at")),
		})
	return r.queryCursor[dbAlbum](ctx, query)
}

// RefreshPlayCounts updates the play count and last play date annotations for all albums, based
// on the media files associated with them.
func (r *albumRepository) RefreshPlayCounts(ctx context.Context) (int64, error) {
	query := Expr(`
with play_counts as (
    select user_id, album_id, sum(play_count) as total_play_count, max(play_date) as last_play_date
    from media_file
             join annotation on item_id = media_file.id
    group by user_id, album_id
)
insert into annotation (user_id, item_id, item_type, play_count, play_date)
select user_id, album_id, 'album', total_play_count, last_play_date
from play_counts
where total_play_count > 0
on conflict (user_id, item_id, item_type) do update
    set play_count = excluded.play_count,
        play_date  = excluded.play_date;
`)
	return r.executeSQL(ctx, query)
}

func (r *albumRepository) purgeEmpty(ctx context.Context, libraryIDs ...int) error {
	del := Delete(r.tableName).Where(Expr("id not in (select distinct(album_id) from media_file)"))
	// If libraryIDs are specified, only purge albums from those libraries
	if len(libraryIDs) > 0 {
		del = del.Where(Eq{"library_id": libraryIDs})
	}
	c, err := r.executeSQL(ctx, del)
	if err != nil {
		return fmt.Errorf("purging empty albums: %w", err)
	}
	if c > 0 {
		log.Debug(ctx, "Purged empty albums", "totalDeleted", c)
	}
	return nil
}

var albumSearchConfig = searchConfig{
	NaturalOrder: "album.rowid",
	OrderBy:      []SQL{"name"},
	MBIDFields:   []SQL{"mbz_album_id", "mbz_release_group_id"},
}

func (r *albumRepository) Search(ctx context.Context, q string, options ...model.QueryOptions) (model.Albums, error) {
	var opts model.QueryOptions
	if len(options) > 0 {
		opts = options[0]
	}
	albums, err := r.doSearch[dbAlbum](ctx, r.selectAlbum(ctx, options...), q, albumSearchConfig, opts)
	if err != nil {
		return nil, fmt.Errorf("searching album %q: %w", q, err)
	}
	r.hydrateArtwork(ctx, albums)
	return albums, nil
}

func (r *albumRepository) Count(ctx context.Context, options ...rest.QueryOptions) (int64, error) {
	return r.CountAll(ctx, r.parseRestOptions(ctx, options...))
}

func (r *albumRepository) Read(ctx context.Context, id string) (*model.Album, error) {
	al, err := r.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	hideServerPath(ctx, &al.LibraryPath)
	return al, nil
}

func (r *albumRepository) ReadAll(ctx context.Context, options ...rest.QueryOptions) ([]model.Album, error) {
	albums, err := r.GetAll(ctx, r.parseRestOptions(ctx, options...))
	for i := range albums {
		hideServerPath(ctx, &albums[i].LibraryPath)
	}
	return albums, err
}

var _ model.AlbumRepository = (*albumRepository)(nil)
var _ rest.Repository[model.Album] = (*albumRepository)(nil)
