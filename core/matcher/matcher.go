package matcher

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/agents"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/str"
)

// Matcher matches agent song results to local library tracks.
type Matcher struct {
	ds model.DataStore
}

// New creates a new Matcher with the given DataStore.
func New(ds model.DataStore) *Matcher {
	return &Matcher{ds: ds}
}

// MatchSongs matches agent songs to library tracks and returns up to count
// tracks in the input's order. See the package documentation for the matching
// algorithm.
//
// Each library track appears at most once, unless the same input song is
// repeated: identical input songs intentionally yield repeated output tracks,
// while distinct songs that resolve to the same track are deduplicated. Songs
// that cannot be matched are skipped.
func (m *Matcher) MatchSongs(ctx context.Context, songs []agents.Song, count int) (model.MediaFiles, error) {
	if len(songs) == 0 {
		return nil, nil
	}
	matches, err := m.resolveMatches(ctx, songs)
	if err != nil {
		return nil, err
	}
	return orderAndDedup(songs, matches, count), nil
}

// MatchSongsIndexed matches agent songs to library tracks and returns a map from
// input-song index to matched track, letting callers correlate results back to
// the input slice. Unmatched songs are omitted from the map. Unlike MatchSongs,
// results are not deduplicated. See the package documentation for the matching
// algorithm.
func (m *Matcher) MatchSongsIndexed(ctx context.Context, songs []agents.Song) (map[int]model.MediaFile, error) {
	if len(songs) == 0 {
		return nil, nil
	}
	return m.resolveMatches(ctx, songs)
}

// resolveMatches resolves each input song to its best-matching library track,
// keyed by the song's index. Loaders run in priority order (ID > MBID > ISRC >
// Title); each only fills indices not already matched by a higher-priority loader.
func (m *Matcher) resolveMatches(ctx context.Context, songs []agents.Song) (map[int]model.MediaFile, error) {
	result := make(map[int]model.MediaFile, len(songs))
	if err := m.matchByID(ctx, songs, result); err != nil {
		return nil, fmt.Errorf("failed to match tracks by ID: %w", err)
	}
	if err := m.matchByMBID(ctx, songs, result); err != nil {
		return nil, fmt.Errorf("failed to match tracks by MBID: %w", err)
	}
	if err := m.matchByISRC(ctx, songs, result); err != nil {
		return nil, fmt.Errorf("failed to match tracks by ISRC: %w", err)
	}
	// The title phase is best-effort: a DB failure there must not discard the exact
	// matches already found by the higher-priority phases. Only surface it as fatal
	// when nothing matched at all.
	if err := m.matchByTitle(ctx, songs, result); err != nil {
		if len(result) == 0 {
			return nil, fmt.Errorf("failed to match tracks by title: %w", err)
		}
		log.Warn(ctx, "Title matching failed; returning matches from exact phases only", err)
	}
	return result, nil
}

// matchByID fills result with direct ID matches.
func (m *Matcher) matchByID(ctx context.Context, songs []agents.Song, result map[int]model.MediaFile) error {
	var ids []string
	for _, s := range songs {
		if s.ID != "" {
			ids = append(ids, s.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	res, err := m.ds.MediaFile().GetAll(ctx, model.QueryOptions{
		Filters: sqlb.And{
			sqlb.Eq{"media_file.id": ids},
			sqlb.Eq{"missing": false},
		},
	})
	if err != nil {
		return err
	}
	byID := make(map[string]model.MediaFile, len(res))
	for _, mf := range res {
		byID[mf.ID] = mf // media_file.id is unique, so no dedup needed
	}
	for i, s := range songs {
		if s.ID == "" {
			continue
		}
		if mf, ok := byID[s.ID]; ok {
			result[i] = mf
		}
	}
	return nil
}

// matchByMBID fills result with MusicBrainz Recording ID matches, skipping
// songs already matched by a higher-priority loader.
func (m *Matcher) matchByMBID(ctx context.Context, songs []agents.Song, result map[int]model.MediaFile) error {
	var mbids []string
	for i, s := range songs {
		if _, done := result[i]; done {
			continue
		}
		if s.MBID != "" {
			mbids = append(mbids, s.MBID)
		}
	}
	if len(mbids) == 0 {
		return nil
	}
	res, err := m.ds.MediaFile().GetAll(ctx, model.QueryOptions{
		Filters: sqlb.And{
			sqlb.Eq{"mbz_recording_id": mbids},
			sqlb.Eq{"missing": false},
		},
	})
	if err != nil {
		return err
	}
	byMBID := make(map[string]model.MediaFile, len(res))
	for _, mf := range res {
		if id := mf.MbzRecordingID; id != "" {
			if _, ok := byMBID[id]; !ok {
				byMBID[id] = mf
			}
		}
	}
	for i, s := range songs {
		if _, done := result[i]; done {
			continue
		}
		if s.MBID == "" {
			continue
		}
		if mf, ok := byMBID[s.MBID]; ok {
			result[i] = mf
		}
	}
	return nil
}

// matchByISRC fills result with ISRC tag matches, skipping songs already
// matched by a higher-priority loader.
func (m *Matcher) matchByISRC(ctx context.Context, songs []agents.Song, result map[int]model.MediaFile) error {
	var isrcs []string
	for i, s := range songs {
		if _, done := result[i]; done {
			continue
		}
		if s.ISRC != "" {
			isrcs = append(isrcs, s.ISRC)
		}
	}
	if len(isrcs) == 0 {
		return nil
	}
	res, err := m.ds.MediaFile().GetAllByTags(ctx, model.TagISRC, isrcs, model.QueryOptions{
		Filters: sqlb.Eq{"missing": false},
		Sort:    "starred desc, rating desc, year asc, compilation asc",
	})
	if err != nil {
		return err
	}
	byISRC := make(map[string]model.MediaFile, len(res))
	for _, mf := range res {
		for _, isrc := range mf.Tags.Values(model.TagISRC) {
			if _, ok := byISRC[isrc]; !ok {
				byISRC[isrc] = mf
			}
		}
	}
	for i, s := range songs {
		if _, done := result[i]; done {
			continue
		}
		if s.ISRC == "" {
			continue
		}
		if mf, ok := byISRC[s.ISRC]; ok {
			result[i] = mf
		}
	}
	return nil
}

// queryArtist is one of a song's artists. A non-empty id is matched directly, skipping name/MBID
// resolution; name is pre-sanitized (article-stripped).
type queryArtist struct {
	id   string
	name string
	mbid string
}

// songQuery represents a normalized query for matching a song to library tracks.
type songQuery struct {
	title      string
	artists    []queryArtist
	album      string
	albumMBID  string
	durationMs uint32
}

// matchScore combines title/album similarity with metadata specificity for ranking matches.
type matchScore struct {
	titleSimilarity   float64
	durationProximity float64
	preferredMatch    bool
	specificityLevel  int
	artistOverlap     int
	albumSimilarity   float64
}

// betterThan returns true if this score beats another.
// Identity signals (specificity, overlap) outrank the taste signal (preferred).
func (s matchScore) betterThan(other matchScore) bool {
	if s.titleSimilarity != other.titleSimilarity {
		return s.titleSimilarity > other.titleSimilarity
	}
	if s.durationProximity != other.durationProximity {
		return s.durationProximity > other.durationProximity
	}
	if s.specificityLevel != other.specificityLevel {
		return s.specificityLevel > other.specificityLevel
	}
	if s.artistOverlap != other.artistOverlap {
		return s.artistOverlap > other.artistOverlap
	}
	if s.preferredMatch != other.preferredMatch {
		return s.preferredMatch
	}
	return s.albumSimilarity > other.albumSimilarity
}

// sanitizedTrack holds pre-sanitized fields for a media file. Each fetched track is sanitized once
// and shared by every query: a copy per query would cost memory for queries × tracks, and agents
// send dozens of songs by one artist. The `mf` field is a pointer to avoid copying the large
// MediaFile struct.
type sanitizedTrack struct {
	mf       *model.MediaFile
	title    string
	artist   string
	album    string
	credited []string // distinct IDs of the track's main artists (role=artist)
}

func newSanitizedTrack(mf *model.MediaFile) sanitizedTrack {
	t := sanitizedTrack{
		mf:     mf,
		title:  str.SanitizeFieldForSorting(mf.Title),
		artist: str.SanitizeFieldForSortingNoArticle(mf.Artist),
		album:  str.SanitizeFieldForSorting(mf.Album),
	}
	for _, p := range mf.Participants[model.RoleArtist] {
		if !slices.Contains(t.credited, p.ID) {
			t.credited = append(t.credited, p.ID)
		}
	}
	return t
}

// ownedArtists is one query's view of the resolved artists: the artist IDs it owns, and the MBID
// of each resolved artist (from the artist table; mf.MbzArtistID is not populated on the bulk path).
type ownedArtists struct {
	ids   map[string]struct{}
	mbids map[string]string
}

// overlap counts the owned artists the track credits.
func (o ownedArtists) overlap(t sanitizedTrack) int {
	n := 0
	for _, id := range t.credited {
		if _, ok := o.ids[id]; ok {
			n++
		}
	}
	return n
}

// identifies reports whether the track credits an owned artist that is the query artist, by
// Navidrome ID (the strongest signal, our own primary key) or by MBID.
func (o ownedArtists) identifies(a queryArtist, t sanitizedTrack) bool {
	for _, id := range t.credited {
		if _, ok := o.ids[id]; !ok {
			continue
		}
		if (a.id != "" && id == a.id) || (a.mbid != "" && o.mbids[id] == a.mbid) {
			return true
		}
	}
	return false
}

// computeSpecificityLevel determines how well query metadata matches a track (0-5), taking the best
// level achievable across any of the query's artists. Fields must be pre-sanitized.
//
// A query artist counts as an identity match when the track credits it (see identifies); that
// identity then unlocks the album tiers.
// Name matching is the lowest fallback for an artist with no identity match (e.g. a cover credited
// to a different artist by the same name).
func computeSpecificityLevel(q songQuery, t sanitizedTrack, owned ownedArtists, albumThreshold float64) int {
	best := 0
	albumOK := q.album != "" && similarityRatio(t.album, q.album) >= albumThreshold
	for _, a := range q.artists {
		identity := owned.identifies(a, t)
		level := 0
		switch {
		case identity && q.albumMBID != "" && t.mf.MbzAlbumID == q.albumMBID:
			level = 5
		case identity && q.album != "" && albumOK:
			level = 4
		case a.name != "" && q.album != "" && t.artist == a.name && albumOK:
			level = 3
		case identity:
			level = 2
		case a.name != "" && t.artist == a.name:
			level = 1
		}
		if level > best {
			best = level
		}
	}
	return best
}

// indexedQuery pairs a normalized songQuery with the index of the input song
// it came from, so title matches can be written back to result by index.
type indexedQuery struct {
	index int
	query songQuery
}

// matchByTitle fills result with fuzzy title+artist matches, skipping songs
// already matched by a higher-priority loader.
func (m *Matcher) matchByTitle(ctx context.Context, songs []agents.Song, result map[int]model.MediaFile) error {
	queries := groupQueries(songs, result)
	if len(queries) == 0 {
		return nil
	}

	resolved, err := m.resolveArtists(ctx, queries)
	if err != nil || len(resolved.allIDs) == 0 {
		return err
	}

	tracks, err := m.streamTracksCreditedTo(ctx, resolved.allIDs)
	if err != nil {
		return err
	}

	// Score each track as it streams in and keep only the best per query, so memory grows with the
	// number of queries, not with the artists' track counts.
	queriesByArtist := map[string][]int{}
	for qi, iq := range queries {
		for id := range resolved.byQuery[iq.index] {
			queriesByArtist[id] = append(queriesByArtist[id], qi)
		}
	}
	type bestMatch struct {
		score matchScore
		mf    model.MediaFile
		found bool
	}
	best := make([]bestMatch, len(queries))
	threshold := float64(conf.Server().Matcher.FuzzyThreshold) / 100.0
	preferStarred := conf.Server().Matcher.PreferStarred
	var qis []int
	for mf, err := range tracks {
		if err != nil {
			return err
		}
		t := newSanitizedTrack(&mf)
		qis = qis[:0]
		for _, id := range t.credited {
			qis = append(qis, queriesByArtist[id]...)
		}
		// A track may credit several of the query's artists; score it once per query.
		slices.Sort(qis)
		qis = slices.Compact(qis)
		for _, qi := range qis {
			// Strictly better only, so score ties go to the first fetched.
			if score, ok := resolved.score(queries[qi], t, threshold, preferStarred); ok && (!best[qi].found || score.betterThan(best[qi].score)) {
				best[qi] = bestMatch{score: score, mf: mf, found: true}
			}
		}
	}
	for qi, b := range best {
		if b.found {
			result[queries[qi].index] = b.mf
		}
	}
	return nil
}

// groupQueries builds one normalized title query per still-unmatched song, carrying its full
// artist set. An artist is usable if it carries a Navidrome ID, an MBID or a non-empty sanitized name;
// songs with no usable artist are skipped (the title phase needs at least one to scope the query).
func groupQueries(songs []agents.Song, result map[int]model.MediaFile) []indexedQuery {
	var queries []indexedQuery
	for i, s := range songs {
		if _, done := result[i]; done {
			continue
		}
		var artists []queryArtist
		for _, a := range s.Artists {
			name := str.SanitizeFieldForSortingNoArticle(a.Name)
			if a.ID == "" && name == "" && a.MBID == "" {
				continue
			}
			artists = append(artists, queryArtist{id: a.ID, name: name, mbid: a.MBID})
		}
		if len(artists) == 0 {
			continue
		}
		queries = append(queries, indexedQuery{index: i, query: songQuery{
			title:      str.SanitizeFieldForSorting(s.Name),
			artists:    artists,
			album:      str.SanitizeFieldForSorting(s.Album),
			albumMBID:  s.AlbumMBID,
			durationMs: s.Duration,
		}})
	}
	return queries
}

// resolvedArtists holds the agent artists resolved to artist-table rows, keyed by the query index
// that owns them. Routing is always by stable artist ID, never by name.
type resolvedArtists struct {
	byQuery map[int]map[string]struct{} // query index -> set of resolved artist IDs
	mbid    map[string]string           // artist ID -> its MBID (from the artist table)
	allIDs  []string                    // every resolved artist ID, for the track lookup
}

// resolveArtists resolves every artist of every query to artist-table rows. Artists that carry a
// Navidrome ID are owned directly (no name/MBID lookup). The remaining names/MBIDs are resolved in
// one batched query. Ownership is recorded per query index.
func (m *Matcher) resolveArtists(ctx context.Context, queries []indexedQuery) (resolvedArtists, error) {
	res := resolvedArtists{
		byQuery: make(map[int]map[string]struct{}, len(queries)),
		mbid:    make(map[string]string),
	}
	allIDs := map[string]struct{}{} // de-dupe across fast-path + resolved

	// One pending entry per non-ID artist (carrying the query that owns it). ID-bearing artists
	// take the fast-path and are owned directly.
	type pendingArtist struct {
		name, mbid string
		query      int
	}
	var pending []pendingArtist
	for _, iq := range queries {
		for _, a := range iq.query.artists {
			if a.id != "" {
				addToSet(res.byQuery, iq.index, a.id) // ID fast-path: own directly
				allIDs[a.id] = struct{}{}
				continue
			}
			pending = append(pending, pendingArtist{name: a.name, mbid: a.mbid, query: iq.index})
		}
	}
	// query indices that supplied each order name / each MBID (skip the empty key — an artist may
	// have only one of name/mbid).
	nameToQueries := map[string][]int{}
	mbidToQueries := map[string][]int{}
	for _, p := range pending {
		if p.name != "" {
			nameToQueries[p.name] = append(nameToQueries[p.name], p.query)
		}
		if p.mbid != "" {
			mbidToQueries[p.mbid] = append(mbidToQueries[p.mbid], p.query)
		}
	}

	// Query the artist table for name/MBID artists AND for the fast-path IDs (so their MBIDs are
	// available for specificity scoring).
	var filter sqlb.Or
	if len(nameToQueries) > 0 {
		filter = append(filter, sqlb.Eq{"order_artist_name": slices.Collect(maps.Keys(nameToQueries))})
	}
	if len(mbidToQueries) > 0 {
		filter = append(filter, sqlb.Eq{"mbz_artist_id": slices.Collect(maps.Keys(mbidToQueries))})
	}
	if len(allIDs) > 0 {
		filter = append(filter, sqlb.Eq{"id": slices.Collect(maps.Keys(allIDs))})
	}
	if len(filter) > 0 {
		artists, err := m.ds.Artist().GetAll(ctx, model.QueryOptions{Filters: filter})
		if err != nil {
			return resolvedArtists{}, err
		}
		for _, a := range artists {
			res.mbid[a.ID] = a.MbzArtistID
			allIDs[a.ID] = struct{}{}
			for _, idx := range nameToQueries[a.OrderArtistName] {
				addToSet(res.byQuery, idx, a.ID)
			}
			if a.MbzArtistID != "" {
				for _, idx := range mbidToQueries[a.MbzArtistID] {
					addToSet(res.byQuery, idx, a.ID)
				}
			}
		}
	}

	res.allIDs = slices.Collect(maps.Keys(allIDs))
	return res, nil
}

func addToSet(m map[int]map[string]struct{}, k int, v string) {
	if m[k] == nil {
		m[k] = map[string]struct{}{}
	}
	m[k][v] = struct{}{}
}

// streamTracksCreditedTo streams every non-missing track credited to any of the given artists as
// the main artist (role='artist', not albumartist: that avoids tribute/compilation false
// positives). The non-correlated id IN (subquery) materializes the matching ids once from the
// media_file_artists(artist_id) covering index, far cheaper than a correlated EXISTS that re-runs
// per row.
func (m *Matcher) streamTracksCreditedTo(ctx context.Context, artistIDs []string) (model.MediaFileCursor, error) {
	return m.ds.MediaFile().GetCursorWithArtwork(ctx, model.QueryOptions{
		Filters: sqlb.And{
			sqlb.Expr("media_file.id IN (SELECT media_file_id FROM media_file_artists "+
				"WHERE role = 'artist' AND artist_id IN (?))", sqlb.List(artistIDs)),
			sqlb.Eq{"missing": false},
		},
		Sort: "starred desc, rating desc, year asc, compilation asc",
	})
}

// durationProximity returns a score from 0.0 to 1.0 indicating how close the track's duration
// is to the target. Returns 1.0 if durationMs is 0 (unknown).
func durationProximity(durationMs uint32, mediaFileDurationSec float32) float64 {
	if durationMs == 0 {
		return 1.0
	}
	durationSec := float64(durationMs) / 1000.0
	diff := math.Abs(durationSec - float64(mediaFileDurationSec))
	return 1.0 / (1.0 + diff)
}

// score rates candidate c, a track crediting one of the query's artists, using combined
// title/album similarity and specificity scoring. It reports false when the title is below threshold.
func (r resolvedArtists) score(iq indexedQuery, c sanitizedTrack, threshold float64, preferStarred bool) (matchScore, bool) {
	q := iq.query
	titleSim := similarityRatio(q.title, c.title)
	if titleSim < threshold {
		return matchScore{}, false
	}
	var albumSim float64
	if q.album != "" {
		albumSim = similarityRatio(q.album, c.album)
	}
	owned := ownedArtists{ids: r.byQuery[iq.index], mbids: r.mbid}
	return matchScore{
		titleSimilarity:   titleSim,
		durationProximity: durationProximity(q.durationMs, c.mf.Duration),
		preferredMatch:    preferStarred && isPreferredTrack(c.mf),
		albumSimilarity:   albumSim,
		specificityLevel:  computeSpecificityLevel(q, c, owned, threshold),
		artistOverlap:     owned.overlap(c),
	}, true
}

func isPreferredTrack(mf *model.MediaFile) bool {
	return mf.Starred || mf.Rating >= 4
}

// orderAndDedup builds the final ordered result from the per-index matches,
// applying the count limit and deduplication. A library track is added at most
// once unless the same input song appears more than once (callers rely on that
// 1:1 positional behavior for identical duplicate inputs).
func orderAndDedup(songs []agents.Song, matches map[int]model.MediaFile, count int) model.MediaFiles {
	mfs := make(model.MediaFiles, 0, len(songs))
	addedBy := make(map[string]int, len(songs))

	for i, s := range songs {
		if len(mfs) == count {
			break
		}
		mf, found := matches[i]
		if !found {
			continue
		}
		if prevIdx, alreadyAdded := addedBy[mf.ID]; alreadyAdded {
			if !s.Equals(songs[prevIdx]) {
				continue
			}
		} else {
			addedBy[mf.ID] = i
		}
		mfs = append(mfs, mf)
	}
	return mfs
}

// similarityRatio returns the Jaro-Winkler similarity of two strings, from 0.0 to 1.0.
// It compares runes, as different CJK or Cyrillic letters share bytes, but weighs each one by its UTF-8 length.
func similarityRatio(a, b string) float64 {
	if a == b {
		return 1.0
	}
	if len(a) == 0 || len(b) == 0 {
		return 0.0
	}
	return jaroWinkler([]rune(a), []rune(b))
}

// jaroWinkler raises the Jaro similarity of strings that start with the same letters.
func jaroWinkler(a, b []rune) float64 {
	const (
		boostThreshold = 0.7
		boostFactor    = 0.1
		maxPrefix      = 4
	)
	score := jaro(a, b)
	if score <= boostThreshold {
		return score
	}
	common := 0
	for common < min(len(a), len(b)) && a[common] == b[common] {
		common++
	}
	prefix := min(maxPrefix, utf8Len(a[:common]))
	return score + boostFactor*float64(prefix)*(1-score)
}

// jaro returns the Jaro similarity of two non-empty strings.
func jaro(a, b []rune) float64 {
	window := max(0, max(len(a), len(b))/2-1)
	matchedB := make([]bool, len(b))
	matchesA := make([]rune, 0, len(a))
	for i, r := range a {
		for j := max(0, i-window); j < min(len(b), i+window+1); j++ {
			if !matchedB[j] && b[j] == r {
				matchedB[j] = true
				matchesA = append(matchesA, r)
				break
			}
		}
	}
	if len(matchesA) == 0 {
		return 0
	}

	// Two matched letters in a different order in b make one transposition.
	outOfOrder, k := 0, 0
	for j, r := range b {
		if !matchedB[j] {
			continue
		}
		if matchesA[k] != r {
			outOfOrder += utf8.RuneLen(r)
		}
		k++
	}
	matches, transpositions := float64(utf8Len(matchesA)), float64(outOfOrder/2)
	return (matches/float64(utf8Len(a)) + matches/float64(utf8Len(b)) + (matches-transpositions)/matches) / 3
}

func utf8Len(runes []rune) int {
	n := 0
	for _, r := range runes {
		n += utf8.RuneLen(r)
	}
	return n
}
