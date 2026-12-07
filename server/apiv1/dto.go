package apiv1

import (
	"context"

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

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nullableInt(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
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
			UserName:           i.User.UserName,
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
func toTrack(mf model.MediaFile, inc includeSet) Track {
	t := Track{
		Id:                 mf.ID,
		Title:              mf.Title,
		DisplayArtist:      knownArtist(mf.Artist),
		Artists:            toArtistRefs(mf.Participants[model.RoleArtist]),
		DisplayAlbumArtist: knownArtist(mf.AlbumArtist),
		AlbumArtists:       toArtistRefs(mf.Participants[model.RoleAlbumArtist]),
		TrackNumber:        nullableInt(mf.TrackNumber),
		DiscNumber:         nullableInt(mf.DiscNumber),
		DiscSubtitle:       nullable(mf.DiscSubtitle),
		Year:               nullableInt(mf.Year),
		Genres:             slice.Map(mf.Genres, func(g model.Genre) EntityRef { return EntityRef{Id: g.ID, Name: g.Name} }),
		Duration:           mf.Duration,
		Format:             mf.Suffix,
		BitRate:            nullableInt(mf.BitRate),
		Size:               mf.Size,
		Compilation:        mf.Compilation,
		ExplicitStatus:     toExplicitStatus(mf.ExplicitStatus),
		LibraryId:          mf.LibraryID,
		AddedAt:            mf.AddedAt,
		UpdatedAt:          mf.UpdatedAt,
	}
	if mf.Album != consts.UnknownAlbum {
		t.Album = &EntityRef{Id: mf.AlbumID, Name: mf.Album}
	}
	if inc.allTags || len(inc.tagNames) > 0 {
		t.Tags = new(toTags(mf.Tags, inc))
	}
	if inc.extras["participants"] {
		t.Participants = new(toParticipants(mf.Participants))
	}
	if inc.extras["replayGain"] {
		t.ReplayGain = &TrackReplayGain{
			TrackGain: mf.RGTrackGain, TrackPeak: mf.RGTrackPeak, AlbumGain: mf.RGAlbumGain, AlbumPeak: mf.RGAlbumPeak,
		}
	}
	if inc.extras["musicBrainz"] {
		t.MusicBrainz = &TrackMusicBrainz{
			RecordingId:    nullable(mf.MbzRecordingID),
			ReleaseTrackId: nullable(mf.MbzReleaseTrackID),
			AlbumId:        nullable(mf.MbzAlbumID),
			ReleaseGroupId: nullable(mf.MbzReleaseGroupID),
			ArtistId:       nullable(mf.MbzArtistID),
			AlbumArtistId:  nullable(mf.MbzAlbumArtistID),
		}
	}
	if inc.extras["audio"] {
		t.Audio = &TrackAudio{
			Codec:      nullable(mf.Codec),
			SampleRate: nullableInt(mf.SampleRate),
			BitDepth:   nullableInt(gg.V(mf.BitDepth)),
			Channels:   nullableInt(mf.Channels),
		}
	}
	if inc.extras["dates"] {
		t.Dates = &TrackDates{
			Date:         nullable(mf.Date),
			OriginalDate: nullable(mf.OriginalDate),
			ReleaseDate:  nullable(mf.ReleaseDate),
		}
	}
	if inc.extras["path"] {
		t.Path = &mf.Path
	}
	return t
}

func knownArtist(name string) *string {
	if name == consts.UnknownArtist {
		return nil
	}
	return nullable(name)
}

func toArtistRefs(list model.ParticipantList) []EntityRef {
	refs := []EntityRef{}
	for _, p := range list {
		if p.Name != consts.UnknownArtist {
			refs = append(refs, EntityRef{Id: p.ID, Name: p.Name})
		}
	}
	return refs
}

func toParticipants(participants model.Participants) map[string][]TrackParticipant {
	out := make(map[string][]TrackParticipant, len(participants))
	for role, list := range participants {
		for _, p := range list {
			if p.Name != consts.UnknownArtist {
				out[role.String()] = append(out[role.String()], TrackParticipant{Id: p.ID, Name: p.Name, SubRole: nullable(p.SubRole)})
			}
		}
	}
	return out
}

// toTags sends [] for a requested tag the track lacks, so clients can tell "asked, none" from "not asked".
func toTags(tags model.Tags, inc includeSet) map[string][]string {
	out := map[string][]string{}
	if inc.allTags {
		for name, values := range tags {
			out[string(name)] = values
		}
	}
	for _, name := range inc.tagNames {
		out[name] = append([]string{}, tags.Values(model.TagName(name))...)
	}
	return out
}

func toExplicitStatus(s string) *TrackExplicitStatus {
	switch s {
	case "e":
		return new(TrackExplicitStatusExplicit)
	case "c":
		return new(TrackExplicitStatusClean)
	}
	return nil
}
