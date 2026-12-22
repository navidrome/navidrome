package jellyfin

import (
	"encoding/json"
	"net/http"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/server/jellyfin/dto"
)

type authenticateByNameRequest struct {
	Username string `json:"Username"`
	Pw       string `json:"Pw"`
}

func (api *Router) authenticateByName(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body authenticateByNameRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}

	// Navidrome stores recoverable passwords; this mirrors Subsonic's validateCredentials plaintext path.
	usr, err := api.ds.User().FindByUsernameWithPassword(ctx, body.Username)
	if err == nil && body.Pw != "" && usr.Password == body.Pw {
		api.signIn(w, r, usr)
		return
	}
	if err == nil {
		_, err = auth.PlayerFromPassword(ctx, api.ds, usr, body.Pw)
	}
	if err != nil {
		log.Warn(ctx, "Jellyfin API: invalid login", "username", body.Username, "remoteAddr", r.RemoteAddr, err)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	// The key is its own access token, so revoking it signs the client out
	api.signInWithToken(w, r, usr, body.Pw)
}

func (api *Router) signIn(w http.ResponseWriter, r *http.Request, usr *model.User) {
	token, err := auth.CreateAPIToken(usr, auth.AudienceJellyfin)
	if err != nil {
		api.internalError(w, r, err)
		return
	}
	api.signInWithToken(w, r, usr, token)
}

func (api *Router) signInWithToken(w http.ResponseWriter, r *http.Request, usr *model.User, token string) {
	ctx := r.Context()
	// Best-effort, like the web UI's validateLogin: without it, Jellyfin-only users show a
	// never/stale "Last Login" in the admin UI.
	if err := api.ds.User().UpdateLastLoginAt(ctx, usr.ID); err != nil {
		log.Error(ctx, "Jellyfin API: could not update last login date", "username", usr.UserName, err)
	}

	a := parseMediaBrowserAuth(r)
	serverID := api.serverID(ctx)
	api.ok(w, r, dto.AuthenticationResult{
		User:        userToDto(usr, serverName(), serverID),
		SessionInfo: dto.NewSessionInfo(usr, a.Client, a.DeviceId, a.Device, a.Version, serverID),
		AccessToken: token,
		ServerId:    serverID,
	})
}

// userToDto builds the User object clients expect. Finamp reads Policy and Configuration right after
// login and null-crashes if absent, so both are filled with Navidrome-appropriate defaults.
func userToDto(u *model.User, serverName, serverID string) *dto.UserDto {
	return &dto.UserDto{
		Name:                  u.UserName,
		Id:                    dto.EncodeID(u.ID), // hex like every other id, so lowercased paths stay valid
		ServerId:              serverID,
		ServerName:            serverName,
		HasPassword:           true,
		HasConfiguredPassword: true,
		Policy:                userPolicy(u),
		Configuration:         userConfiguration(),
	}
}

func userPolicy(u *model.User) *dto.UserPolicy {
	return &dto.UserPolicy{
		IsAdministrator:                  u.IsAdmin,
		IsHidden:                         false,
		EnableCollectionManagement:       false,
		EnableSubtitleManagement:         false,
		EnableLyricManagement:            false,
		IsDisabled:                       false,
		BlockedTags:                      []string{},
		AllowedTags:                      []string{},
		EnableUserPreferenceAccess:       true,
		AccessSchedules:                  []string{},
		BlockUnratedItems:                []string{},
		EnableRemoteControlOfOtherUsers:  false,
		EnableSharedDeviceControl:        false,
		EnableRemoteAccess:               true,
		EnableLiveTvManagement:           false,
		EnableLiveTvAccess:               true,
		EnableMediaPlayback:              true,
		EnableAudioPlaybackTranscoding:   true,
		EnableVideoPlaybackTranscoding:   true,
		EnablePlaybackRemuxing:           true,
		ForceRemoteSourceTranscoding:     false,
		EnableContentDeletion:            false,
		EnableContentDeletionFromFolders: []string{},
		EnableContentDownloading:         conf.Server().EnableDownloads,
		EnableSyncTranscoding:            true,
		EnableMediaConversion:            true,
		EnabledDevices:                   []string{},
		EnableAllDevices:                 true,
		EnabledChannels:                  []string{},
		EnableAllChannels:                false,
		EnabledFolders:                   []string{},
		EnableAllFolders:                 true,
		InvalidLoginAttemptCount:         0,
		LoginAttemptsBeforeLockout:       -1,
		MaxActiveSessions:                0,
		EnablePublicSharing:              true,
		BlockedMediaFolders:              []string{},
		BlockedChannels:                  []string{},
		RemoteClientBitrateLimit:         0,
		AuthenticationProviderId:         "",
		PasswordResetProviderId:          "",
		SyncPlayAccess:                   "CreateAndJoinGroups",
	}
}

func userConfiguration() *dto.UserConfiguration {
	return &dto.UserConfiguration{
		PlayDefaultAudioTrack:      true,
		SubtitleLanguagePreference: "",
		DisplayMissingEpisodes:     false,
		GroupedFolders:             []string{},
		SubtitleMode:               "Default",
		DisplayCollectionsView:     false,
		EnableLocalPassword:        false,
		OrderedViews:               []string{},
		LatestItemsExcludes:        []string{},
		MyMediaExcludes:            []string{},
		HidePlayedInLatest:         true,
		RememberAudioSelections:    true,
		RememberSubtitleSelections: true,
		EnableNextEpisodeAutoPlay:  true,
		CastReceiverId:             "",
	}
}
