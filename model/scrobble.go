package model

import (
	"context"
	"time"

	"github.com/deluan/rest"
)

type Scrobble struct {
	ID             int64  `db:"id" json:"id"`
	MediaFileID    string `db:"media_file_id" json:"mediaFileId"`
	UserID         string `json:"-"`
	SubmissionTime int64  `db:"submission_time" json:"submissionTime"`
}

type ScrobbleRepository interface {
	rest.Repository[Scrobble]
	CountAll(ctx context.Context, options ...QueryOptions) (int64, error)
	Get(ctx context.Context, id string) (*Scrobble, error)
	GetAll(ctx context.Context, options ...QueryOptions) (Scrobbles, error)
	RecordScrobble(ctx context.Context, mediaFileID string, submissionTime time.Time) error
}

type Scrobbles []Scrobble
