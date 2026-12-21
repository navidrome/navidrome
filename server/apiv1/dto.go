package apiv1

import (
	"context"
	"slices"
	"strconv"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/apiauth"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/slice"
)

func toScopes(in []string) []Scope {
	return slice.Map(in, func(s string) Scope { return Scope(s) })
}

// fromScopeRequests keeps nil (all scopes) apart from an empty list (no scopes).
func fromScopeRequests(in *[]ScopeRequest) []string {
	if in == nil {
		return nil
	}
	return append([]string{}, *in...)
}

func nullable[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

func toGrant(g model.Grant, currentID string) Grant {
	return Grant{
		Id:            g.ID,
		Name:          g.Name,
		Client:        g.Client,
		ClientVersion: nullable(g.ClientVersion),
		Scopes:        toScopes(g.Scopes),
		Provider:      g.Provider,
		CreatedAt:     g.CreatedAt,
		LastUsedAt:    g.LastUsedAt,
		LastUsedIp:    nullable(g.LastUsedIP),
		Current:       g.ID == currentID,
	}
}

func toGrantCreated(i *apiauth.Issued) GrantCreated {
	return GrantCreated{
		Secret: i.Secret,
		Grant:  toGrant(i.Grant, i.Grant.ID),
		User: AuthUser{
			Id:                 i.User.ID,
			Username:           i.User.UserName,
			Name:               i.User.Name,
			IsAdmin:            i.User.IsAdmin,
			PasswordChangeable: apiauth.PasswordChangeable(i.User),
		},
	}
}

func clientMeta(c CredentialsRequest) apiauth.ClientMeta {
	return apiauth.ClientMeta{Client: c.Client, Name: gg.V(c.Name), ClientVersion: gg.V(c.ClientVersion)}
}

// principalFrom fails closed if the gate did not attach a principal to the context.
func principalFrom(ctx context.Context) (*apiauth.Principal, error) {
	p, ok := apiauth.PrincipalFrom(ctx)
	if !ok || p == nil {
		return nil, model.ErrInvalidAuth
	}
	return p, nil
}

// toTrack hides the scanner's [Unknown Album] and [Unknown Artist] placeholders: API v1 sends null or [] instead.
func toTrack(mf model.MediaFile, inc includeSet, mbzArtistIDs map[string]string) Track {
	t := Track{
		Id:            mf.ID,
		Title:         mf.Title,
		DisplayArtist: knownArtist(mf.Artist),
		Artists:       toArtistRefs(mf.Participants[model.RoleArtist]),
		TrackNumber:   nullable(mf.TrackNumber),
		DiscNumber:    nullable(mf.DiscNumber),
		Year:          nullable(mf.Year),
		Duration:      mf.Duration,
		AddedAt:       mf.AddedAt,
		UpdatedAt:     mf.UpdatedAt,
		Image:         toImage(mf.CoverArtID(), mf.ItemImage),
	}
	if mf.Album != consts.UnknownAlbum {
		t.Release = &EntityRef{Id: mf.AlbumID, Name: mf.Album}
	}
	if inc.has("displayReleaseArtist") {
		t.DisplayReleaseArtist = new(knownArtist(mf.AlbumArtist))
	}
	if inc.has("releaseArtists") {
		t.ReleaseArtists = new(toArtistRefs(mf.Participants[model.RoleAlbumArtist]))
	}
	if inc.has("discSubtitle") {
		t.DiscSubtitle = new(nullable(mf.DiscSubtitle))
	}
	if inc.has("genres") {
		t.Genres = new(toGenreRefs(mf.Genres))
	}
	if inc.has("compilation") {
		t.Compilation = new(mf.Compilation)
	}
	if inc.has("missing") {
		t.Missing = new(mf.Missing)
	}
	if inc.has("explicitStatus") {
		t.ExplicitStatus = new(toExplicitStatus(mf.ExplicitStatus))
	}
	if inc.has("tags") {
		t.Tags = new(toTags(mf.Tags, inc["tags"]))
	}
	if inc.has("participants") {
		t.Participants = new(toParticipants(mf.Participants, inc["participants"]))
	}
	if inc.has("replayGain") {
		want := inc.asked("replayGain")
		t.ReplayGain = &TrackReplayGain{
			TrackGain: when(want("trackGain"), mf.RGTrackGain),
			TrackPeak: when(want("trackPeak"), mf.RGTrackPeak),
			AlbumGain: when(want("albumGain"), mf.RGAlbumGain),
			AlbumPeak: when(want("albumPeak"), mf.RGAlbumPeak),
		}
	}
	if inc.has("musicBrainz") {
		want := inc.asked("musicBrainz")
		t.MusicBrainz = &TrackMusicBrainz{
			RecordingId:    when(want("recordingId"), nullable(mf.MbzRecordingID)),
			ReleaseTrackId: when(want("releaseTrackId"), nullable(mf.MbzReleaseTrackID)),
			AlbumId:        when(want("albumId"), nullable(mf.MbzAlbumID)),
			ReleaseGroupId: when(want("releaseGroupId"), nullable(mf.MbzReleaseGroupID)),
		}
		if want("artistIds") {
			t.MusicBrainz.ArtistIds = new(participantMbzIDs(mf.Participants, mbzArtistIDs))
		}
	}
	if inc.has("audio") {
		want := inc.asked("audio")
		t.Audio = &TrackAudio{
			Codec:      when(want("codec"), nullable(mf.Codec)),
			BitRate:    when(want("bitRate"), nullable(mf.BitRate)),
			SampleRate: when(want("sampleRate"), nullable(mf.SampleRate)),
			BitDepth:   when(want("bitDepth"), nullable(gg.V(mf.BitDepth))),
			Channels:   when(want("channels"), nullable(mf.Channels)),
		}
	}
	if inc.has("dates") {
		want := inc.asked("dates")
		t.Dates = &TrackDates{
			RecordingDate: when(want("recordingDate"), nullable(mf.Date)),
			OriginalDate:  when(want("originalDate"), nullable(mf.OriginalDate)),
			ReleaseDate:   when(want("releaseDate"), nullable(mf.ReleaseDate)),
		}
	}
	if inc.has("file") {
		want := inc.asked("file")
		t.File = &TrackFile{
			Path:   when(want("path"), mf.Path),
			Suffix: when(want("suffix"), mf.Suffix),
			Size:   when(want("size"), mf.Size),
		}
	}
	if inc.has("library") {
		want := inc.asked("library")
		t.Library = &TrackLibrary{
			Id:   when(want("id"), strconv.Itoa(mf.LibraryID)),
			Name: when(want("name"), mf.LibraryName),
			Path: when(want("path"), mf.LibraryPath),
		}
	}
	return t
}

// when returns a pointer to v when its member was asked, and nil, which leaves the member out, when it was not.
func when[T any](asked bool, v T) *T {
	if !asked {
		return nil
	}
	return &v
}

// toRelease hides the scanner's [Unknown Artist] placeholder, as toTrack does.
func toRelease(al model.Album, inc includeSet, mbzArtistIDs map[string]string) Release {
	r := Release{
		Id:             al.ID,
		Name:           al.Name,
		DisplayArtist:  knownArtist(al.AlbumArtist),
		Artists:        toArtistRefs(al.Participants[model.RoleAlbumArtist]),
		Year:           nullable(al.MaxYear),
		TrackCount:     al.SongCount,
		Duration:       al.Duration,
		Compilation:    al.Compilation,
		ExplicitStatus: toExplicitStatus(al.ExplicitStatus),
		AddedAt:        al.RecentlyAddedAt(),
		UpdatedAt:      al.UpdatedAt,
		Image:          toImage(al.CoverArtID(), al.ItemImage),
	}
	if inc.has("images") {
		r.Images = new(toImages(r.Image))
	}
	if inc.has("genres") {
		r.Genres = new(toGenreRefs(al.Genres))
	}
	if inc.has("tags") {
		r.Tags = new(toTags(al.Tags, inc["tags"]))
	}
	if inc.has("participants") {
		r.Participants = new(toParticipants(al.Participants, inc["participants"]))
	}
	if inc.has("musicBrainz") {
		want := inc.asked("musicBrainz")
		r.MusicBrainz = &ReleaseMusicBrainz{
			AlbumId:        when(want("albumId"), nullable(al.MbzAlbumID)),
			ReleaseGroupId: when(want("releaseGroupId"), nullable(al.MbzReleaseGroupID)),
		}
		if want("artistIds") {
			r.MusicBrainz.ArtistIds = new(participantMbzIDs(al.Participants, mbzArtistIDs))
		}
	}
	if inc.has("replayGain") {
		want := inc.asked("replayGain")
		r.ReplayGain = &ReleaseReplayGain{
			AlbumGain: when(want("albumGain"), al.RGAlbumGain),
			AlbumPeak: when(want("albumPeak"), al.RGAlbumPeak),
		}
	}
	if inc.has("dates") {
		want := inc.asked("dates")
		r.Dates = &ReleaseDates{
			RecordingDate: when(want("recordingDate"), nullable(al.Date)),
			OriginalDate:  when(want("originalDate"), nullable(al.OriginalDate)),
			ReleaseDate:   when(want("releaseDate"), nullable(al.ReleaseDate)),
		}
	}
	if inc.has("library") {
		want := inc.asked("library")
		r.Library = &ReleaseLibrary{
			Id:   when(want("id"), strconv.Itoa(al.LibraryID)),
			Name: when(want("name"), al.LibraryName),
			Path: when(want("path"), al.LibraryPath),
		}
	}
	if inc.has("size") {
		r.Size = new(al.Size)
	}
	if inc.has("missing") {
		r.Missing = new(al.Missing)
	}
	return r
}

func toArtist(a model.Artist, inc includeSet) Artist {
	artist := Artist{
		Id: a.ID, Name: a.Name,
		AddedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
		Image: toImage(a.CoverArtID(), a.ItemImage),
	}
	if inc.has("images") {
		artist.Images = new(toImages(artist.Image))
	}
	if inc.has("releaseCount") {
		artist.ReleaseCount = new(a.AlbumCount)
	}
	if inc.has("trackCount") {
		artist.TrackCount = new(a.SongCount)
	}
	if inc.has("libraries") {
		artist.Libraries = new(slice.Map(a.Libraries, func(lib model.Library) EntityRef {
			return EntityRef{Id: strconv.Itoa(lib.ID), Name: lib.Name}
		}))
	}
	if inc.has("roles") {
		var roles []ArtistRole
		for name, role := range apiRoles() {
			if _, ok := a.Stats[role]; ok {
				roles = append(roles, name)
			}
		}
		slices.Sort(roles)
		artist.Roles = &roles
	}
	if inc.has("sortName") {
		artist.SortName = new(nullable(a.SortArtistName))
	}
	if inc.has("biography") {
		artist.Biography = new(nullable(a.Biography))
	}
	if inc.has("musicBrainzId") {
		artist.MusicBrainzId = new(nullable(a.MbzArtistID))
	}
	if inc.has("missing") {
		artist.Missing = new(a.Missing)
	}
	return artist
}

// participantMbzIDs is never nil: a nil map would encode as null, which the spec forbids.
func participantMbzIDs(participants model.Participants, mbzArtistIDs map[string]string) map[string]string {
	ids := map[string]string{}
	for _, list := range participants {
		for _, p := range list {
			if id, ok := mbzArtistIDs[p.ID]; ok && p.ID != consts.UnknownArtistID && p.Name != consts.UnknownArtist {
				ids[p.ID] = id
			}
		}
	}
	return ids
}

func knownArtist(name string) *string {
	if name == consts.UnknownArtist {
		return nil
	}
	return nullable(name)
}

// knownParticipants converts the participants, dropping the scanner's [Unknown Artist] placeholder.
func knownParticipants[T any](list model.ParticipantList, to func(model.Participant) T) []T {
	var out []T
	for _, p := range list {
		if p.Name != consts.UnknownArtist {
			out = append(out, to(p))
		}
	}
	return out
}

func toGenreRefs(genres model.Genres) []EntityRef {
	return slice.Map(genres, func(g model.Genre) EntityRef { return EntityRef{Id: g.ID, Name: g.Name} })
}

func toArtistRefs(list model.ParticipantList) []EntityRef {
	return knownParticipants(list, func(p model.Participant) EntityRef { return EntityRef{Id: p.ID, Name: p.Name} })
}

// toParticipants sends every role the track has when roles is nil, and [] for a named role it lacks.
func toParticipants(participants model.Participants, roles map[string]bool) map[string][]Participant {
	out := make(map[string][]Participant, len(participants))
	for role := range roles {
		out[role] = nil
	}
	for role, list := range participants {
		known := knownParticipants(list, func(p model.Participant) Participant {
			return Participant{Id: p.ID, Name: p.Name, SubRole: nullable(p.SubRole)}
		})
		if name := apiRole(role); (roles == nil && len(known) > 0) || roles[name] {
			out[name] = known
		}
	}
	return out
}

// apiRole names a role on the wire, where API v1 says "release" for what the model calls "album".
func apiRole(r model.Role) string {
	if r == model.RoleAlbumArtist {
		return "releaseartist"
	}
	return r.String()
}

// toTags sends every tag when names is nil, and [] for a named tag the track lacks, so clients can tell
// "asked, none" from "not asked".
func toTags(tags model.Tags, names map[string]bool) map[string][]string {
	out := map[string][]string{}
	if names == nil {
		for name, values := range tags {
			out[string(name)] = values
		}
	}
	for name := range names {
		out[name] = tags.Values(model.TagName(name))
	}
	return out
}

// explicitStatuses maps each stored explicit status to the one the API sends.
var explicitStatuses = map[string]string{"e": "explicit", "c": "clean"}

func toExplicitStatus(s string) *string {
	if sent, ok := explicitStatuses[s]; ok {
		return &sent
	}
	return nil
}
