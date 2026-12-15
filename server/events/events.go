package events

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"time"
	"unicode"

	"github.com/navidrome/navidrome/log"
)

type eventCtxKey string

const (
	broadcastToAllKey eventCtxKey = "broadcastToAll"
	adminsOnlyKey     eventCtxKey = "adminsOnly"
)

// ToAdmins marks ctx so that the event reaches only admins' clients.
func ToAdmins(ctx context.Context) context.Context {
	return context.WithValue(ctx, adminsOnlyKey, true)
}

// broadcastToAll marks ctx so that the event also reaches the sender's own client and other users' clients.
func broadcastToAll(ctx context.Context) context.Context {
	return context.WithValue(ctx, broadcastToAllKey, true)
}

type Event interface {
	Name(Event) string
	Data(Event) string
}

type baseEvent struct{}

func (e *baseEvent) Name(evt Event) string {
	str := strings.TrimPrefix(reflect.TypeOf(evt).String(), "*events.")
	return str[:0] + string(unicode.ToLower(rune(str[0]))) + str[1:]
}

func (e *baseEvent) Data(evt Event) string {
	data, err := json.Marshal(evt)
	if err != nil {
		log.Error("Error encoding event", "event", e.Name(evt), err)
	}
	return string(data)
}

type ScanStatus struct {
	baseEvent
	Scanning    bool          `json:"scanning"`
	Count       int64         `json:"count"`
	FolderCount int64         `json:"folderCount"`
	Error       string        `json:"error"`
	ScanType    string        `json:"scanType"`
	ElapsedTime time.Duration `json:"elapsedTime"`
}

type KeepAlive struct {
	baseEvent
	TS int64 `json:"ts"`
}

type ServerStart struct {
	baseEvent
	StartTime time.Time `json:"startTime"`
	Version   string    `json:"version"`
}

const Any = "*"

type RefreshResource struct {
	baseEvent
	resources map[string][]string
}

type NowPlayingCount struct {
	baseEvent
	Count int `json:"count"`
}

type PodcastEpisodeProgress struct {
	baseEvent
	EpisodeID       string `json:"episodeId"`
	ChannelID       string `json:"channelId"`
	DownloadedBytes int64  `json:"downloadedBytes"`
	Size            int64  `json:"size"`
	Duration        int    `json:"duration,omitempty"`
	Status          string `json:"status,omitempty"`
}

func (rr *RefreshResource) With(resource string, ids ...string) *RefreshResource {
	if rr.resources == nil {
		rr.resources = make(map[string][]string)
	}
	if len(ids) == 0 {
		rr.resources[resource] = append(rr.resources[resource], Any)
	}
	rr.resources[resource] = append(rr.resources[resource], ids...)
	return rr
}

func (rr *RefreshResource) Data(evt Event) string {
	if rr.resources == nil {
		return `{"*":"*"}`
	}
	r := evt.(*RefreshResource)
	data, err := json.Marshal(r.resources)
	if err != nil {
		log.Error("Error encoding refresh event", err)
	}
	return string(data)
}
