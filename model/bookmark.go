package model

import (
	"context"
	"time"
)

type Bookmarkable struct {
	BookmarkPosition int64 `db:",readonly" json:"bookmarkPosition"`
}

type BookmarkableRepository interface {
	AddBookmark(ctx context.Context, id, comment string, position int64) error
	DeleteBookmark(ctx context.Context, id string) error
	GetBookmarks(ctx context.Context) (Bookmarks, error)
}

type Bookmark struct {
	Item      MediaFile `db:"item" json:"item"`
	Comment   string    `db:"comment" json:"comment"`
	Position  int64     `db:"position" json:"position"`
	ChangedBy string    `db:"changed_by" json:"changed_by"`
	CreatedAt time.Time `db:"created_at" json:"createdAt"`
	UpdatedAt time.Time `db:"updated_at" json:"updatedAt"`
}

type Bookmarks []Bookmark
