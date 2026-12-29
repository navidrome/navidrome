package model

import (
	"context"
	"time"

	"github.com/deluan/rest"
	"github.com/navidrome/navidrome/consts"
)

type Radio struct {
	Annotations `db:",readonly"`
	ItemImage   `db:",readonly"`

	ID            string    `db:"id" json:"id"`
	StreamUrl     string    `db:"stream_url" json:"streamUrl"`
	Name          string    `db:"name" json:"name"`
	HomePageUrl   string    `db:"home_page_url" json:"homePageUrl"`
	UploadedImage string    `db:"uploaded_image" json:"uploadedImage,omitempty"`
	CreatedAt     time.Time `db:"created_at,noupdate" json:"createdAt"`
	UpdatedAt     time.Time `db:"updated_at" json:"updatedAt"`
}

func (r Radio) CoverArtID() ArtworkID {
	return artworkIDFromRadio(r)
}

func (r Radio) UploadedImagePath() string {
	return UploadedImagePath(consts.EntityRadio, r.UploadedImage)
}

type Radios []Radio

type RadioRepository interface {
	AnnotatedRepository
	rest.Repository[Radio]
	rest.Persistable[Radio]
	CountAll(ctx context.Context, options ...QueryOptions) (int64, error)
	Exists(ctx context.Context, id string) (bool, error)
	Get(ctx context.Context, id string) (*Radio, error)
	GetAll(ctx context.Context, options ...QueryOptions) (Radios, error)
	Put(ctx context.Context, u *Radio, colsToUpdate ...string) error
}
