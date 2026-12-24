package deezer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/agents"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/cache"
	"github.com/navidrome/navidrome/utils/httpclient"
	"github.com/navidrome/navidrome/utils/slice"
	"github.com/navidrome/navidrome/utils/str"
)

const deezerAgentName = "deezer"
const deezerApiPictureXlSize = 1000
const deezerApiPictureBigSize = 500
const deezerApiPictureMediumSize = 250
const deezerApiPictureSmallSize = 56
const deezerArtistSearchLimit = 50
const deezerAlbumSearchLimit = 25

var _ agents.AlbumImageRetriever = (*deezerAgent)(nil)

type deezerAgent struct {
	dataStore model.DataStore
	client    *client
	languages []string
}

func deezerConstructor(dataStore model.DataStore) agents.Interface {
	agent := &deezerAgent{
		dataStore: dataStore,
		languages: conf.Server().Deezer.Languages,
	}
	httpClient := httpclient.New(consts.DefaultHttpClientTimeOut)
	cachedHttpClient := cache.NewHTTPClient(httpClient, consts.DefaultHttpClientTimeOut)
	probeClient := httpclient.New(consts.DefaultHttpClientTimeOut)
	probeClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	agent.client = newClient(cachedHttpClient, probeClient)
	return agent
}

func (s *deezerAgent) AgentName() string {
	return deezerAgentName
}

func (s *deezerAgent) GetArtistImages(ctx context.Context, _, name, mbid string) ([]agents.ExternalImage, error) {
	artist, err := s.resolveArtist(ctx, name, mbid)
	var images []agents.ExternalImage
	if err == nil {
		images, err = s.realImages(ctx, artist.PictureXl, artist.PictureBig, artist.PictureMedium, artist.PictureSmall)
	}
	if err != nil {
		if errors.Is(err, agents.ErrNotFound) {
			log.Debug(ctx, "Artist image not found in deezer", "artist", name)
		} else {
			log.Error(ctx, "Error calling deezer", "artist", name, err)
		}
		return nil, err
	}
	return images, nil
}

func (s *deezerAgent) GetAlbumImages(ctx context.Context, name, artist, _ string) ([]agents.ExternalImage, error) {
	album, err := s.searchAlbum(ctx, name, artist)
	var images []agents.ExternalImage
	if err == nil {
		images, err = s.realImages(ctx, album.CoverXl, album.CoverBig, album.CoverMedium, album.CoverSmall)
	}
	if err != nil {
		if errors.Is(err, agents.ErrNotFound) {
			log.Debug(ctx, "Album image not found in deezer", "album", name, "artist", artist)
		} else {
			log.Error(ctx, "Error calling deezer", "album", name, "artist", artist, err)
		}
		return nil, err
	}
	return images, nil
}

// searchAlbum takes only an exact title match: Deezer ranks editions like "OK Computer OKNOTOK 1997 2017" alongside the original.
// Both sides are cleared because the artwork pipeline sends names with typographic punctuation replaced.
func (s *deezerAgent) searchAlbum(ctx context.Context, name, artist string) (*Album, error) {
	albums, err := s.client.searchAlbums(ctx, artist, name, deezerAlbumSearchLimit)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(albums, func(a Album) bool {
		return strings.EqualFold(str.Clear(a.Title), str.Clear(name)) && strings.EqualFold(str.Clear(a.Artist.Name), str.Clear(artist))
	})
	if i < 0 {
		log.Trace(ctx, "No album matched the searched title and artist", "album", name, "artist", artist, "found", len(albums))
		return nil, agents.ErrNotFound
	}
	return &albums[i], nil
}

// emptyImageID matches Deezer's URL for a missing image id; the CDN does not always redirect it.
var emptyImageID = regexp.MustCompile(`/images/[^/]+//`)

// realImages returns ErrNotFound when Deezer has no picture: its URLs then point at a generic placeholder.
func (s *deezerAgent) realImages(ctx context.Context, xl, big, medium, small string) ([]agents.ExternalImage, error) {
	var res []agents.ExternalImage
	for _, img := range []agents.ExternalImage{
		{URL: xl, Size: deezerApiPictureXlSize},
		{URL: big, Size: deezerApiPictureBigSize},
		{URL: medium, Size: deezerApiPictureMediumSize},
		{URL: small, Size: deezerApiPictureSmallSize},
	} {
		if img.URL != "" {
			res = append(res, img)
		}
	}
	if len(res) == 0 || emptyImageID.MatchString(res[0].URL) {
		return nil, agents.ErrNotFound
	}
	// Every size shares one image id, so probing the largest answers for all of them.
	placeholder, err := s.client.isPlaceholderImage(ctx, res[0].URL)
	if err != nil {
		return nil, err
	}
	if placeholder {
		return nil, agents.ErrNotFound
	}
	return res, nil
}

func (s *deezerAgent) resolveArtist(ctx context.Context, name, mbid string) (*Artist, error) {
	if mbid != "" {
		deezerID, err := s.client.deezerArtistIDForMBID(ctx, mbid)
		if err != nil {
			log.Debug(ctx, "MusicBrainz lookup for Deezer artist failed, falling back to name search", "artist", name, "mbid", mbid, err)
		} else if deezerID > 0 {
			artist, err := s.client.getArtist(ctx, deezerID)
			if err == nil {
				log.Trace(ctx, "Resolved Deezer artist via MusicBrainz", "name", artist.Name, "id", artist.ID, "mbid", mbid)
				return artist, nil
			}
			log.Debug(ctx, "Deezer artist from MusicBrainz link not found, falling back to name search", "artist", name, "mbid", mbid, "deezer_id", deezerID, err)
		}
	}
	return s.searchArtist(ctx, name)
}

func (s *deezerAgent) searchArtist(ctx context.Context, name string) (*Artist, error) {
	artists, err := s.client.searchArtists(ctx, name, deezerArtistSearchLimit)
	if err != nil {
		return nil, err
	}

	log.Trace(ctx, "Artists found", "count", len(artists), "searched_name", name)
	for i := range artists {
		log.Trace(ctx, fmt.Sprintf("Artists found #%d", i), "name", artists[i].Name, "id", artists[i].ID, "link", artists[i].Link)
		if i > 2 {
			break
		}
	}

	// Deezer's RANKING order isn't reliable for homonyms: rank name matches
	// ahead of non-matches, prefer an exact-case match, then the most fans.
	rank := func(a Artist) int {
		switch {
		case a.Name == name:
			return 2
		case strings.EqualFold(a.Name, name):
			return 1
		default:
			return 0
		}
	}
	slices.SortFunc(artists, func(a, b Artist) int {
		return cmp.Or(
			cmp.Compare(rank(b), rank(a)),
			cmp.Compare(b.NbFan, a.NbFan),
			cmp.Compare(a.ID, b.ID),
		)
	})
	best := artists[0]
	if !strings.EqualFold(best.Name, name) {
		log.Trace(ctx, "No artist matched the searched name", "searched_name", name, "found_name", artists[0].Name)
		return nil, agents.ErrNotFound
	}
	log.Trace(ctx, "Found artist", "name", best.Name, "id", best.ID, "link", best.Link, "nb_fan", best.NbFan)
	return new(best), nil
}

func (s *deezerAgent) GetSimilarArtists(ctx context.Context, _, name, mbid string, limit int) ([]agents.Artist, error) {
	artist, err := s.resolveArtist(ctx, name, mbid)
	if err != nil {
		return nil, err
	}

	related, err := s.client.getRelatedArtists(ctx, artist.ID)
	if err != nil {
		return nil, err
	}

	res := slice.Map(related, func(r Artist) agents.Artist {
		return agents.Artist{
			Name: r.Name,
		}
	})
	if len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

func (s *deezerAgent) GetArtistTopSongs(ctx context.Context, _, artistName, mbid string, count int) ([]agents.Song, error) {
	artist, err := s.resolveArtist(ctx, artistName, mbid)
	if err != nil {
		return nil, err
	}

	tracks, err := s.client.getTopTracks(ctx, artist.ID, count)
	if err != nil {
		return nil, err
	}

	res := slice.Map(tracks, func(r Track) agents.Song {
		return agents.Song{
			Name:     r.Title,
			Album:    r.Album.Title,
			Duration: uint32(r.Duration * 1000), // Convert seconds to milliseconds
		}
	})
	return res, nil
}

func (s *deezerAgent) GetArtistBiography(ctx context.Context, _, name, mbid string) (string, error) {
	artist, err := s.resolveArtist(ctx, name, mbid)
	if err != nil {
		return "", err
	}

	for _, lang := range s.languages {
		bio, err := s.client.getArtistBio(ctx, artist.ID, lang)
		if err == nil && bio != "" {
			return bio, nil
		}
		log.Debug(ctx, "Deezer/artist.bio returned empty/error, trying next language", "artist", name, "lang", lang, err)
	}
	return "", agents.ErrNotFound
}

func init() {
	conf.AddHook(func() {
		if conf.Server().Deezer.Enabled {
			agents.Register(deezerAgentName, deezerConstructor)
		}
	})
}
