package deezer

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
)

const musicBrainzAPIBase = "https://musicbrainz.org/ws/2"

// deezerArtistURL matches Deezer artist pages linked from MusicBrainz url-rels.
var deezerArtistURL = regexp.MustCompile(`(?i)deezer\.com/artist/(\d+)`)

type mbArtistResponse struct {
	Relations []mbURLRelation `json:"relations"`
}

type mbURLRelation struct {
	URL mbLinkedURL `json:"url"`
}

type mbLinkedURL struct {
	Resource string `json:"resource"`
}

func deezerArtistIDFromURL(resource string) (int, bool) {
	m := deezerArtistURL.FindStringSubmatch(resource)
	if len(m) < 2 {
		return 0, false
	}
	id, err := strconv.Atoi(m[1])
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func (c *client) deezerArtistIDForMBID(ctx context.Context, mbid string) (int, error) {
	params := url.Values{}
	params.Set("inc", "url-rels")
	params.Set("fmt", "json")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("%s/artist/%s", musicBrainzAPIBase, url.PathEscape(mbid)), nil)
	if err != nil {
		return 0, err
	}
	req.URL.RawQuery = params.Encode()

	var body mbArtistResponse
	if err := c.makeRequest(req, &body); err != nil {
		return 0, err
	}
	for _, rel := range body.Relations {
		if id, ok := deezerArtistIDFromURL(rel.URL.Resource); ok {
			return id, nil
		}
	}
	return 0, nil
}
