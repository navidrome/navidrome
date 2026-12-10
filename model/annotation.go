package model

import (
	"context"
	"time"
)

type Annotations struct {
	PlayCount     int64      `db:"play_count" json:"playCount,omitempty"`
	PlayDate      *time.Time `db:"play_date" json:"playDate,omitempty"`
	Rating        int        `db:"rating" json:"rating,omitempty"`
	RatedAt       *time.Time `db:"rated_at" json:"ratedAt,omitempty"`
	Starred       bool       `db:"starred" json:"starred,omitempty"`
	StarredAt     *time.Time `db:"starred_at" json:"starredAt,omitempty"`
	AverageRating float64    `db:"average_rating" json:"averageRating,omitempty"`
}

type AnnotatedRepository interface {
	IncPlayCount(ctx context.Context, itemID string, ts time.Time) error
	SetStar(ctx context.Context, starred bool, itemIDs ...string) error
	SetRating(ctx context.Context, rating int, itemID string) error
	ReassignAnnotation(ctx context.Context, prevID string, newID string) error
}
