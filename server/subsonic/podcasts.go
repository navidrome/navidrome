package subsonic

import (
	"context"
	"net/http"
	"time"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/server/subsonic/responses"
	"github.com/navidrome/navidrome/utils/req"
)

func (api *Router) GetPodcasts(r *http.Request) (*responses.Subsonic, error) {
	p := req.Params(r)
	id := p.StringOr("id", "")
	includeEpisodes := p.BoolOr("includeEpisodes", true)
	ctx := r.Context()

	channels, err := api.loadPodcastChannels(ctx, id, includeEpisodes)
	if err != nil {
		return nil, err
	}
	extras := api.loadChannelExtras(ctx, channels, includeEpisodes)

	resp := newResponse()
	resp.Podcasts = &responses.Podcasts{}
	for _, ch := range channels {
		resp.Podcasts.Channel = append(resp.Podcasts.Channel, buildPodcastChannel(ch, extras, includeEpisodes))
	}
	return resp, nil
}

// loadPodcastChannels returns the channel with the given id, or all channels when id is empty.
func (api *Router) loadPodcastChannels(ctx context.Context, id string, includeEpisodes bool) (model.PodcastChannels, error) {
	chRepo := api.ds.PodcastChannel()
	if id == "" {
		return chRepo.GetAll(ctx, includeEpisodes)
	}
	ch, err := chRepo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	channels := model.PodcastChannels{*ch}
	if includeEpisodes {
		eps, err := api.ds.PodcastEpisode().GetByChannel(ctx, id)
		if err != nil {
			return nil, err
		}
		channels[0].Episodes = eps
	}
	return channels, nil
}

// podcastChannelExtras holds the Podcasting 2.0 data that is stored apart from the channels, by channel or episode ID.
type podcastChannelExtras struct {
	persons       map[string]model.PodcastPersons
	podroll       map[string]model.PodcastPodrollItems
	liveItems     map[string]*model.PodcastLiveItem
	funding       map[string]model.PodcastFundingItems
	images        map[string]model.PodcastImages
	epTranscripts map[string]model.PodcastTranscripts
	epPersons     map[string]model.PodcastPersons
	epImages      map[string]model.PodcastImages
}

// loadChannelExtras bulk-loads the extra data of channels. A repository error leaves its part empty.
func (api *Router) loadChannelExtras(ctx context.Context, channels model.PodcastChannels, includeEpisodes bool) podcastChannelExtras {
	channelIDs := make([]string, len(channels))
	for i, ch := range channels {
		channelIDs[i] = ch.ID
	}
	x := podcastChannelExtras{
		persons:   make(map[string]model.PodcastPersons),
		podroll:   make(map[string]model.PodcastPodrollItems),
		liveItems: make(map[string]*model.PodcastLiveItem),
		funding:   make(map[string]model.PodcastFundingItems),
		images:    make(map[string]model.PodcastImages),
	}
	for _, chID := range channelIDs {
		if persons, err := api.ds.PodcastPerson().GetByChannel(ctx, chID); err == nil {
			x.persons[chID] = persons
		}
		if li, err := api.ds.PodcastLiveItem().GetByChannel(ctx, chID); err == nil {
			x.liveItems[chID] = li
		}
	}
	allPodrolls, _ := api.ds.PodcastPodroll().GetByChannels(ctx, channelIDs)
	for _, pr := range allPodrolls {
		x.podroll[pr.ChannelID] = append(x.podroll[pr.ChannelID], pr)
	}
	allFunding, _ := api.ds.PodcastFunding().GetByChannels(ctx, channelIDs)
	for _, f := range allFunding {
		x.funding[f.ChannelID] = append(x.funding[f.ChannelID], f)
	}
	allImages, _ := api.ds.PodcastImage().GetByChannels(ctx, channelIDs)
	for _, img := range allImages {
		x.images[img.ChannelID] = append(x.images[img.ChannelID], img)
	}
	if includeEpisodes {
		api.loadEpisodeExtras(ctx, channels, &x)
	}
	return x
}

// loadEpisodeExtras bulk-loads the transcripts, persons and images of the episodes of channels.
func (api *Router) loadEpisodeExtras(ctx context.Context, channels model.PodcastChannels, x *podcastChannelExtras) {
	var epIDs []string
	for _, ch := range channels {
		for _, ep := range ch.Episodes {
			epIDs = append(epIDs, ep.ID)
		}
	}
	if len(epIDs) == 0 {
		return
	}
	if all, err := api.ds.PodcastTranscript().GetByEpisodes(ctx, epIDs); err == nil {
		x.epTranscripts = make(map[string]model.PodcastTranscripts)
		for _, t := range all {
			x.epTranscripts[t.EpisodeID] = append(x.epTranscripts[t.EpisodeID], t)
		}
	}
	if all, err := api.ds.PodcastPerson().GetByEpisodes(ctx, epIDs); err == nil {
		x.epPersons = make(map[string]model.PodcastPersons)
		for _, p := range all {
			x.epPersons[p.EpisodeID] = append(x.epPersons[p.EpisodeID], p)
		}
	}
	if all, err := api.ds.PodcastImage().GetByEpisodes(ctx, epIDs); err == nil {
		x.epImages = make(map[string]model.PodcastImages)
		for _, img := range all {
			x.epImages[img.EpisodeID] = append(x.epImages[img.EpisodeID], img)
		}
	}
}

func buildPodcastChannel(ch model.PodcastChannel, x podcastChannelExtras, includeEpisodes bool) responses.PodcastChannel {
	rch := responses.PodcastChannel{
		ID:               ch.ID,
		URL:              ch.URL,
		Title:            ch.Title,
		Description:      ch.Description,
		OriginalImageUrl: ch.ImageURL,
		Status:           string(ch.Status),
		ErrorMessage:     ch.ErrorMessage,
		// Podcasting 2.0 Tier 1 & 2
		PodcastGuid:     ch.PodcastGUID,
		Locked:          ch.Locked,
		Medium:          ch.Medium,
		UpdateFrequency: ch.UpdateFrequency,
		Complete:        ch.Complete,
		LocationName:    ch.LocationName,
		LocationGeo:     ch.LocationGeo,
		LocationOSM:     ch.LocationOSM,
		License:         ch.License,
		PublisherName:   ch.PublisherName,
		PublisherURL:    ch.PublisherURL,
		// Podcasting 2.0 Tier 3
		UsesPodping: ch.UsesPodping,
	}
	for _, p := range x.persons[ch.ID] {
		rch.Person = append(rch.Person, responses.PodcastPersonResp{
			Name:  p.Name,
			Role:  p.Role,
			Group: p.Group,
			Img:   p.Img,
			Href:  p.Href,
		})
	}
	for _, f := range x.funding[ch.ID] {
		rch.Funding = append(rch.Funding, responses.PodcastFundingResp{URL: f.URL, Text: f.Text})
	}
	for _, img := range x.images[ch.ID] {
		rch.Images = append(rch.Images, responses.PodcastImageResp{URL: img.URL, Width: img.Width})
	}
	for _, pr := range x.podroll[ch.ID] {
		rch.Podroll = append(rch.Podroll, responses.PodcastPodrollResp{
			FeedGUID: pr.FeedGUID,
			FeedURL:  pr.FeedURL,
			Title:    pr.Title,
		})
	}
	if li := x.liveItems[ch.ID]; li != nil {
		rch.LiveItem = buildPodcastLiveItem(li)
	}
	if includeEpisodes {
		for _, ep := range ch.Episodes {
			ep.Transcripts = x.epTranscripts[ep.ID]
			ep.Persons = x.epPersons[ep.ID]
			ep.Images = x.epImages[ep.ID]
			rch.Episode = append(rch.Episode, buildPodcastEpisode(ep))
		}
	}
	return rch
}

func buildPodcastLiveItem(li *model.PodcastLiveItem) *responses.PodcastLiveItemResp {
	resp := &responses.PodcastLiveItemResp{
		Status:          li.Status,
		Title:           li.Title,
		GUID:            li.GUID,
		EnclosureURL:    li.EnclosureURL,
		EnclosureType:   li.EnclosureType,
		ContentLinkURL:  li.ContentLinkURL,
		ContentLinkText: li.ContentLinkText,
	}
	if !li.StartTime.IsZero() {
		resp.StartTime = li.StartTime.UTC().Format(time.RFC3339)
	}
	if !li.EndTime.IsZero() {
		resp.EndTime = li.EndTime.UTC().Format(time.RFC3339)
	}
	return resp
}

func (api *Router) GetNewestPodcasts(r *http.Request) (*responses.Subsonic, error) {
	p := req.Params(r)
	count := p.IntOr("count", 20)

	eps, err := api.ds.PodcastEpisode().GetNewest(r.Context(), count)
	if err != nil {
		return nil, err
	}

	resp := newResponse()
	resp.NewestPodcasts = &responses.NewestPodcasts{}
	for _, ep := range eps {
		resp.NewestPodcasts.Episode = append(resp.NewestPodcasts.Episode, buildPodcastEpisode(ep))
	}
	return resp, nil
}

func (api *Router) CreatePodcastChannel(r *http.Request) (*responses.Subsonic, error) {
	if err := requireAdmin(r); err != nil {
		return nil, err
	}
	p := req.Params(r)
	feedURL, err := p.String("url")
	if err != nil {
		return nil, err
	}
	if err := api.podcasts.AddChannel(r.Context(), feedURL); err != nil {
		return nil, err
	}
	return newResponse(), nil
}

func (api *Router) RefreshPodcasts(r *http.Request) (*responses.Subsonic, error) {
	if err := requireAdmin(r); err != nil {
		return nil, err
	}
	if err := api.podcasts.RefreshChannels(r.Context()); err != nil {
		return nil, err
	}
	return newResponse(), nil
}

func (api *Router) DeletePodcastChannel(r *http.Request) (*responses.Subsonic, error) {
	if err := requireAdmin(r); err != nil {
		return nil, err
	}
	p := req.Params(r)
	id, err := p.String("id")
	if err != nil {
		return nil, err
	}
	if err := api.podcasts.DeleteChannel(r.Context(), id); err != nil {
		return nil, err
	}
	return newResponse(), nil
}

func (api *Router) DeletePodcastEpisode(r *http.Request) (*responses.Subsonic, error) {
	if err := requireAdmin(r); err != nil {
		return nil, err
	}
	p := req.Params(r)
	id, err := p.String("id")
	if err != nil {
		return nil, err
	}
	if err := api.podcasts.DeleteEpisode(r.Context(), id); err != nil {
		return nil, err
	}
	return newResponse(), nil
}

func (api *Router) DownloadPodcastEpisode(r *http.Request) (*responses.Subsonic, error) {
	if err := requireAdmin(r); err != nil {
		return nil, err
	}
	p := req.Params(r)
	id, err := p.String("id")
	if err != nil {
		return nil, err
	}
	if err := api.podcasts.DownloadEpisode(r.Context(), id); err != nil {
		return nil, err
	}
	return newResponse(), nil
}

func (api *Router) GetPodcastEpisode(r *http.Request) (*responses.Subsonic, error) {
	p := req.Params(r)
	id, err := p.String("id")
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	ep, err := api.ds.PodcastEpisode().Get(ctx, id)
	if err != nil {
		return nil, err
	}

	ep.Transcripts, _ = api.ds.PodcastTranscript().GetByEpisode(ctx, ep.ID)
	ep.Persons, _ = api.ds.PodcastPerson().GetByEpisode(ctx, ep.ID)
	ep.Images, _ = api.ds.PodcastImage().GetByEpisode(ctx, ep.ID)

	resp := newResponse()
	re := buildPodcastEpisode(*ep)
	resp.PodcastEpisode = &re
	return resp, nil
}

func buildPodcastEpisode(ep model.PodcastEpisode) responses.PodcastEpisode {
	re := responses.PodcastEpisode{
		ID:              ep.ID,
		StreamId:        ep.StreamID,
		ChannelId:       ep.ChannelID,
		Title:           ep.Title,
		Description:     ep.Description,
		Status:          string(ep.Status),
		ErrorMessage:    ep.ErrorMessage,
		Duration:        ep.Duration,
		Size:            ep.Size,
		Suffix:          ep.Suffix,
		ContentType:     ep.ContentType,
		BitRate:         ep.BitRate,
		DownloadedBytes: ep.DownloadedBytes,
		// Podcasting 2.0
		Season:         ep.Season,
		SeasonName:     ep.SeasonName,
		EpisodeNumber:  ep.EpisodeNumber,
		EpisodeDisplay: ep.EpisodeDisplay,
		ChaptersUrl:    ep.ChaptersURL,
		SoundbiteStart: ep.SoundbiteStart,
		SoundbiteDur:   ep.SoundbiteDur,
		LocationName:   ep.LocationName,
		LocationGeo:    ep.LocationGeo,
		LocationOSM:    ep.LocationOSM,
		License:        ep.License,
	}
	if !ep.PublishDate.IsZero() {
		re.PublishDate = ep.PublishDate.UTC().Format(time.RFC3339)
	}
	for _, t := range ep.Transcripts {
		re.Transcript = append(re.Transcript, responses.PodcastTranscriptResp{
			URL:      t.URL,
			Type:     t.MimeType,
			Language: t.Language,
			Rel:      t.Rel,
		})
	}
	for _, p := range ep.Persons {
		re.Person = append(re.Person, responses.PodcastPersonResp{
			Name:  p.Name,
			Role:  p.Role,
			Group: p.Group,
			Img:   p.Img,
			Href:  p.Href,
		})
	}
	for _, img := range ep.Images {
		re.Images = append(re.Images, responses.PodcastImageResp{
			URL:   img.URL,
			Width: img.Width,
		})
	}
	return re
}

func requireAdmin(r *http.Request) error {
	user, ok := request.UserFrom(r.Context())
	if !ok || !user.IsAdmin {
		return newError(responses.ErrorAuthorizationFail)
	}
	return nil
}
