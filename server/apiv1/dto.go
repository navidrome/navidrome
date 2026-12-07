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
func toTrack(mf model.MediaFile, inc includeSet, mbzArtistIDs map[string]string) Track {
	t := Track{
		Id:                 mf.ID,
		Title:              mf.Title,
		DisplayArtist:      knownArtist(mf.Artist),
		Artists:            toArtistRefs(mf.Participants[model.RoleArtist]),
		DisplayAlbumArtist: knownArtist(mf.AlbumArtist),
		AlbumArtists:       toArtistRefs(mf.Participants[model.RoleAlbumArtist]),
		TrackNumber:        nullable(mf.TrackNumber),
		DiscNumber:         nullable(mf.DiscNumber),
		DiscSubtitle:       nullable(mf.DiscSubtitle),
		Year:               nullable(mf.Year),
		Genres:             slice.Map(mf.Genres, func(g model.Genre) EntityRef { return EntityRef{Id: g.ID, Name: g.Name} }),
		Duration:           mf.Duration,
		Format:             mf.Suffix,
		BitRate:            nullable(mf.BitRate),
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
			ArtistIds:      map[string]string{},
		}
		for _, list := range mf.Participants {
			for _, p := range list {
				if id, ok := mbzArtistIDs[p.ID]; ok {
					t.MusicBrainz.ArtistIds[p.ID] = id
				}
			}
		}
	}
	if inc.extras["audio"] {
		t.Audio = &TrackAudio{
			Codec:      nullable(mf.Codec),
			SampleRate: nullable(mf.SampleRate),
			BitDepth:   nullable(gg.V(mf.BitDepth)),
			Channels:   nullable(mf.Channels),
		}
	}
	if inc.extras["dates"] {
		t.Dates = &TrackDates{
			RecordingDate: nullable(mf.Date),
			OriginalDate:  nullable(mf.OriginalDate),
			ReleaseDate:   nullable(mf.ReleaseDate),
		}
	}
	if inc.extras["path"] {
		t.Path = new(mf.Path)
	}
	return t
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

func toArtistRefs(list model.ParticipantList) []EntityRef {
	return knownParticipants(list, func(p model.Participant) EntityRef { return EntityRef{Id: p.ID, Name: p.Name} })
}

func toParticipants(participants model.Participants) map[string][]TrackParticipant {
	out := make(map[string][]TrackParticipant, len(participants))
	for role, list := range participants {
		known := knownParticipants(list, func(p model.Participant) TrackParticipant {
			return TrackParticipant{Id: p.ID, Name: p.Name, SubRole: nullable(p.SubRole)}
		})
		if len(known) > 0 {
			out[role.String()] = known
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
		out[name] = tags.Values(model.TagName(name))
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
