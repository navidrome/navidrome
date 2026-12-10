package model

import (
	"context"
	"time"

	"github.com/deluan/rest"
)

// PodcastPodrollItem represents one entry in a podcast:podroll recommendation list.
type PodcastPodrollItem struct {
	ID        string    `db:"id"         json:"id"`
	ChannelID string    `db:"channel_id" json:"channelId"`
	FeedGUID  string    `db:"feed_guid"  json:"feedGuid,omitempty"`
	FeedURL   string    `db:"feed_url"   json:"feedUrl,omitempty"`
	Title     string    `db:"title"      json:"title,omitempty"`
	SortOrder int       `db:"sort_order" json:"sortOrder"`
	CreatedAt time.Time `db:"created_at" json:"createdAt"`
}

// PodcastLiveItem represents a podcast:liveItem stream associated with a channel.
type PodcastLiveItem struct {
	ID              string    `db:"id"                json:"id"`
	ChannelID       string    `db:"channel_id"        json:"channelId"`
	GUID            string    `db:"guid"              json:"guid,omitempty"`
	Title           string    `db:"title"             json:"title,omitempty"`
	Status          string    `db:"status"            json:"status"`
	StartTime       time.Time `db:"start_time"        json:"startTime,omitempty"`
	EndTime         time.Time `db:"end_time"          json:"endTime,omitempty"`
	EnclosureURL    string    `db:"enclosure_url"     json:"enclosureUrl,omitempty"`
	EnclosureType   string    `db:"enclosure_type"    json:"enclosureType,omitempty"`
	ContentLinkURL  string    `db:"content_link_url"  json:"contentLinkUrl,omitempty"`
	ContentLinkText string    `db:"content_link_text" json:"contentLinkText,omitempty"`
	CreatedAt       time.Time `db:"created_at"        json:"createdAt"`
	UpdatedAt       time.Time `db:"updated_at"        json:"updatedAt"`
}

// PodcastPodrollItems is a slice of PodcastPodrollItem.
type PodcastPodrollItems []PodcastPodrollItem

// PodcastPodrollRepository manages podcast:podroll entries for channels.
type PodcastPodrollRepository interface {
	GetByChannel(ctx context.Context, channelID string) (PodcastPodrollItems, error)
	GetByChannels(ctx context.Context, channelIDs []string) (PodcastPodrollItems, error)
	SaveForChannel(ctx context.Context, channelID string, items []PodcastPodrollItem) error
}

// PodcastLiveItemRepository manages podcast:liveItem entries (one per channel).
type PodcastLiveItemRepository interface {
	GetByChannel(ctx context.Context, channelID string) (*PodcastLiveItem, error)
	Upsert(ctx context.Context, item *PodcastLiveItem) error
	DeleteByChannel(ctx context.Context, channelID string) error
}

type PodcastStatus string

const (
	PodcastStatusNew         PodcastStatus = "new"
	PodcastStatusDownloading PodcastStatus = "downloading"
	PodcastStatusCompleted   PodcastStatus = "completed"
	PodcastStatusError       PodcastStatus = "error"
	PodcastStatusSkipped     PodcastStatus = "skipped"
	PodcastStatusDeleted     PodcastStatus = "deleted"
)

type PodcastChannel struct {
	ID           string        `db:"id"             json:"id"`
	URL          string        `db:"url"            json:"url"`
	Title        string        `db:"title"          json:"title"`
	Description  string        `db:"description"    json:"description"`
	ImageURL     string        `db:"image_url"      json:"imageUrl"`
	Status       PodcastStatus `db:"status"         json:"status"`
	ErrorMessage string        `db:"error_message"  json:"errorMessage"`
	CreatedAt    time.Time     `db:"created_at"     json:"createdAt"`
	UpdatedAt    time.Time     `db:"updated_at"     json:"updatedAt"`

	// Podcasting 2.0 — Tier 1
	PodcastGUID string `db:"podcast_guid" json:"podcastGuid,omitempty"`

	// Podcasting 2.0 — Tier 2
	Locked          bool   `db:"locked"           json:"locked,omitempty"`
	LockedOwner     string `db:"locked_owner"     json:"lockedOwner,omitempty"`
	Medium          string `db:"medium"           json:"medium,omitempty"`
	FundingURL      string `db:"funding_url"      json:"fundingUrl,omitempty"`
	FundingText     string `db:"funding_text"     json:"fundingText,omitempty"`
	UpdateFrequency string `db:"update_frequency" json:"updateFrequency,omitempty"`
	UpdateRRule     string `db:"update_rrule"     json:"updateRRule,omitempty"`
	Complete        bool   `db:"complete"         json:"complete,omitempty"`
	LocationName    string `db:"location_name"    json:"locationName,omitempty"`
	LocationGeo     string `db:"location_geo"     json:"locationGeo,omitempty"`
	LocationOSM     string `db:"location_osm"     json:"locationOsm,omitempty"`
	License         string `db:"license"          json:"license,omitempty"`
	PublisherName   string `db:"publisher_name"   json:"publisherName,omitempty"`
	PublisherURL    string `db:"publisher_url"    json:"publisherUrl,omitempty"`

	// Podcasting 2.0 — Tier 3
	UsesPodping bool                `db:"uses_podping" json:"usesPodping,omitempty"`
	Podroll     PodcastPodrollItems `db:"-"            json:"podroll,omitempty"`
	LiveItem    *PodcastLiveItem    `db:"-"            json:"liveItem,omitempty"`

	// loaded separately
	Episodes     PodcastEpisodes     `db:"-" json:"episodes,omitempty"`
	Persons      PodcastPersons      `db:"-" json:"persons,omitempty"`
	FundingItems PodcastFundingItems `db:"-" json:"funding,omitempty"`
	Images       PodcastImages       `db:"-" json:"images,omitempty"`
}

type PodcastEpisode struct {
	ID              string        `db:"id"               json:"id"`
	ChannelID       string        `db:"channel_id"       json:"channelId"`
	StreamID        string        `db:"stream_id"        json:"streamId"`
	GUID            string        `db:"guid"             json:"guid"`
	Title           string        `db:"title"            json:"title"`
	Description     string        `db:"description"      json:"description"`
	PublishDate     time.Time     `db:"publish_date"     json:"publishDate"`
	Duration        int           `db:"duration"         json:"duration"`
	Size            int64         `db:"size"             json:"size"`
	BitRate         int           `db:"bit_rate"         json:"bitRate"`
	Suffix          string        `db:"suffix"           json:"suffix"`
	ContentType     string        `db:"content_type"     json:"contentType"`
	Path            string        `db:"path"             json:"path"`
	EnclosureURL    string        `db:"enclosure_url"    json:"enclosureUrl"`
	DownloadedBytes int64         `db:"downloaded_bytes" json:"downloadedBytes"`
	Status          PodcastStatus `db:"status"           json:"status"`
	ErrorMessage    string        `db:"error_message"    json:"errorMessage"`
	CreatedAt       time.Time     `db:"created_at"       json:"createdAt"`
	UpdatedAt       time.Time     `db:"updated_at"       json:"updatedAt"`

	// Podcasting 2.0 — Tier 1
	Season         int    `db:"season"          json:"season,omitempty"`
	SeasonName     string `db:"season_name"     json:"seasonName,omitempty"`
	EpisodeNumber  string `db:"episode_number"  json:"episodeNumber,omitempty"`
	EpisodeDisplay string `db:"episode_display" json:"episodeDisplay,omitempty"`
	ChaptersURL    string `db:"chapters_url"    json:"chaptersUrl,omitempty"`
	ChaptersType   string `db:"chapters_type"   json:"chaptersType,omitempty"`

	// Podcasting 2.0 — Tier 2
	SoundbiteStart float64 `db:"soundbite_start" json:"soundbiteStart,omitempty"`
	SoundbiteDur   float64 `db:"soundbite_dur"   json:"soundbiteDur,omitempty"`
	SoundbiteTitle string  `db:"soundbite_title" json:"soundbiteTitle,omitempty"`
	LocationName   string  `db:"location_name"   json:"locationName,omitempty"`
	LocationGeo    string  `db:"location_geo"    json:"locationGeo,omitempty"`
	LocationOSM    string  `db:"location_osm"    json:"locationOsm,omitempty"`
	License        string  `db:"license"         json:"license,omitempty"`

	// loaded separately
	Transcripts PodcastTranscripts `db:"-" json:"transcripts,omitempty"`
	Persons     PodcastPersons     `db:"-" json:"persons,omitempty"`
	Images      PodcastImages      `db:"-" json:"images,omitempty"`
}

type PodcastTranscript struct {
	ID        string    `db:"id"         json:"id"`
	EpisodeID string    `db:"episode_id" json:"episodeId"`
	URL       string    `db:"url"        json:"url"`
	MimeType  string    `db:"mime_type"  json:"type"`
	Language  string    `db:"language"   json:"language,omitempty"`
	Rel       string    `db:"rel"        json:"rel,omitempty"`
	CreatedAt time.Time `db:"created_at" json:"createdAt"`
}

type PodcastPerson struct {
	ID        string    `db:"id"         json:"id"`
	ChannelID string    `db:"channel_id" json:"channelId,omitempty"`
	EpisodeID string    `db:"episode_id" json:"episodeId,omitempty"`
	Name      string    `db:"name"       json:"name"`
	Role      string    `db:"role"       json:"role,omitempty"`
	Group     string    `db:"group_name" json:"group,omitempty"`
	Img       string    `db:"img"        json:"img,omitempty"`
	Href      string    `db:"href"       json:"href,omitempty"`
	CreatedAt time.Time `db:"created_at" json:"createdAt"`
}

type PodcastFundingItem struct {
	ID        string    `db:"id"         json:"id"`
	ChannelID string    `db:"channel_id" json:"channelId"`
	URL       string    `db:"url"        json:"url"`
	Text      string    `db:"text"       json:"text,omitempty"`
	SortOrder int       `db:"sort_order" json:"sortOrder"`
	CreatedAt time.Time `db:"created_at" json:"createdAt"`
}

type PodcastImage struct {
	ID        string    `db:"id"         json:"id"`
	ChannelID string    `db:"channel_id" json:"channelId,omitempty"`
	EpisodeID string    `db:"episode_id" json:"episodeId,omitempty"`
	URL       string    `db:"url"        json:"url"`
	Width     int       `db:"width"      json:"width,omitempty"`
	CreatedAt time.Time `db:"created_at" json:"createdAt"`
}

type PodcastChannels []PodcastChannel
type PodcastEpisodes []PodcastEpisode
type PodcastTranscripts []PodcastTranscript
type PodcastPersons []PodcastPerson
type PodcastFundingItems []PodcastFundingItem
type PodcastImages []PodcastImage

type PodcastChannelRepository interface {
	rest.Repository[PodcastChannel]
	rest.Persistable[PodcastChannel]
	Get(ctx context.Context, id string) (*PodcastChannel, error)
	GetAll(ctx context.Context, withEpisodes bool) (PodcastChannels, error)
	ExistsByURL(ctx context.Context, url string) (bool, error)
	Create(ctx context.Context, channel *PodcastChannel) error
	UpdateChannel(ctx context.Context, channel *PodcastChannel) error
	Delete(ctx context.Context, ids ...string) error
}

type PodcastEpisodeRepository interface {
	Get(ctx context.Context, id string) (*PodcastEpisode, error)
	GetNewest(ctx context.Context, count int) (PodcastEpisodes, error)
	GetByChannel(ctx context.Context, channelID string) (PodcastEpisodes, error)
	GetByChannels(ctx context.Context, channelIDs []string) (PodcastEpisodes, error)
	GetByGUID(ctx context.Context, channelID, guid string) (*PodcastEpisode, error)
	Create(ctx context.Context, ep *PodcastEpisode) error
	Update(ctx context.Context, ep *PodcastEpisode) error
	Delete(ctx context.Context, id string) error
}

type PodcastTranscriptRepository interface {
	GetByEpisode(ctx context.Context, episodeID string) (PodcastTranscripts, error)
	GetByEpisodes(ctx context.Context, episodeIDs []string) (PodcastTranscripts, error)
	Save(ctx context.Context, transcripts []PodcastTranscript) error
	DeleteByEpisode(ctx context.Context, episodeID string) error
}

type PodcastPersonRepository interface {
	GetByChannel(ctx context.Context, channelID string) (PodcastPersons, error)
	GetByEpisode(ctx context.Context, episodeID string) (PodcastPersons, error)
	GetByEpisodes(ctx context.Context, episodeIDs []string) (PodcastPersons, error)
	SaveForChannel(ctx context.Context, channelID string, persons []PodcastPerson) error
	SaveForEpisode(ctx context.Context, episodeID string, persons []PodcastPerson) error
}

type PodcastFundingRepository interface {
	GetByChannel(ctx context.Context, channelID string) (PodcastFundingItems, error)
	GetByChannels(ctx context.Context, channelIDs []string) (PodcastFundingItems, error)
	SaveForChannel(ctx context.Context, channelID string, items []PodcastFundingItem) error
}

type PodcastImageRepository interface {
	GetByChannel(ctx context.Context, channelID string) (PodcastImages, error)
	GetByChannels(ctx context.Context, channelIDs []string) (PodcastImages, error)
	GetByEpisode(ctx context.Context, episodeID string) (PodcastImages, error)
	GetByEpisodes(ctx context.Context, episodeIDs []string) (PodcastImages, error)
	SaveForChannel(ctx context.Context, channelID string, images []PodcastImage) error
	SaveForEpisode(ctx context.Context, episodeID string, images []PodcastImage) error
}
