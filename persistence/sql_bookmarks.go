package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
)

const bookmarkTable = "bookmark"

// bookmarkedRepository is for a table whose rows users can also bookmark.
type bookmarkedRepository struct {
	annotatedRepository
}

// withBookmark adds the logged-in user's bookmark position. idField is the item id in query.
func (r bookmarkedRepository) withBookmark(ctx context.Context, query SelectBuilder, idField SQL) SelectBuilder {
	userID := loggedUser(ctx).ID
	if userID == invalidUserId {
		return query
	}
	return query.
		LeftJoin("bookmark on ("+
			"bookmark.item_id = "+idField+
			" AND bookmark.user_id = ?)", userID).
		Columns("coalesce(position, 0) as bookmark_position")
}

func (r bookmarkedRepository) bmkID(ctx context.Context, itemID ...string) And {
	return And{
		Eq{bookmarkTable + ".user_id": loggedUser(ctx).ID},
		Eq{bookmarkTable + ".item_type": r.tableName},
		Eq{bookmarkTable + ".item_id": itemID},
	}
}

func (r bookmarkedRepository) bmkUpsert(ctx context.Context, itemID, comment string, position int64) error {
	client, _ := request.ClientFrom(ctx)
	user, _ := request.UserFrom(ctx)
	values := map[SQL]any{
		"comment":    comment,
		"position":   position,
		"updated_at": time.Now(),
		"changed_by": client,
	}

	upd := Update(bookmarkTable).Where(r.bmkID(ctx, itemID)).SetMap(values)
	c, err := r.executeSQL(ctx, upd)
	if err == nil {
		log.Debug(ctx, "Updated bookmark", "id", itemID, "user", user.UserName, "position", position, "comment", comment)
	}
	if c == 0 || errors.Is(err, sql.ErrNoRows) {
		values["user_id"] = user.ID
		values["item_type"] = r.tableName
		values["item_id"] = itemID
		values["created_at"] = time.Now()
		values["updated_at"] = time.Now()
		ins := Insert(bookmarkTable).SetMap(values)
		_, err = r.executeSQL(ctx, ins)
		if err != nil {
			return err
		}
		log.Debug(ctx, "Added bookmark", "id", itemID, "user", user.UserName, "position", position, "comment", comment)
	}

	return err
}

func (r bookmarkedRepository) AddBookmark(ctx context.Context, id, comment string, position int64) error {
	user, _ := request.UserFrom(ctx)
	err := r.bmkUpsert(ctx, id, comment, position)
	if err != nil {
		log.Error(ctx, "Error adding bookmark", "id", id, "user", user.UserName, "position", position, "comment", comment)
	}
	return err
}

func (r bookmarkedRepository) DeleteBookmark(ctx context.Context, id string) error {
	user, _ := request.UserFrom(ctx)
	del := Delete(bookmarkTable).Where(r.bmkID(ctx, id))
	_, err := r.executeSQL(ctx, del)
	if err != nil {
		log.Error(ctx, "Error removing bookmark", "id", id, "user", user.UserName)
	}
	return err
}

type bookmark struct {
	UserID    string    `json:"user_id"`
	ItemID    string    `json:"item_id"`
	ItemType  string    `json:"item_type"`
	Comment   string    `json:"comment"`
	Position  int64     `json:"position"`
	ChangedBy string    `json:"changed_by"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (r bookmarkedRepository) GetBookmarks(ctx context.Context) (model.Bookmarks, error) {
	user, _ := request.UserFrom(ctx)

	idField := r.tableName + ".id"
	sq := r.newSelect(ctx).Columns(r.tableName + ".*")
	sq = r.withAnnotation(ctx, sq, idField)
	sq = r.withBookmark(ctx, sq, idField).Where(NotEq{bookmarkTable + ".item_id": nil})
	sq = r.applyLibraryFilter(ctx, sq)
	mfs, err := r.queryModels[dbMediaFile](ctx, sq) // TODO Decouple from media_file
	if err != nil {
		log.Error(ctx, "Error getting mediafiles with bookmarks", "user", user.UserName, err)
		return nil, err
	}

	ids := make([]string, len(mfs))
	mfMap := make(map[string]int)
	for i, mf := range mfs {
		ids[i] = mf.ID
		mfMap[mf.ID] = i
	}

	sq = Select("*").From(bookmarkTable).Where(r.bmkID(ctx, ids...))
	bmks, err := r.queryAll[[]bookmark](ctx, sq)
	if err != nil {
		log.Error(ctx, "Error getting bookmarks", "user", user.UserName, "ids", ids, err)
		return nil, err
	}

	resp := make(model.Bookmarks, len(bmks))
	for i, bmk := range bmks {
		if itemIdx, ok := mfMap[bmk.ItemID]; !ok {
			log.Debug(ctx, "Invalid bookmark", "id", bmk.ItemID, "user", user.UserName)
			continue
		} else {
			resp[i] = model.Bookmark{
				Comment:   bmk.Comment,
				Position:  bmk.Position,
				CreatedAt: bmk.CreatedAt,
				UpdatedAt: bmk.UpdatedAt,
				ChangedBy: bmk.ChangedBy,
				Item:      mfs[itemIdx],
			}
		}
	}
	return resp, nil
}

func (r bookmarkedRepository) reassignBookmark(ctx context.Context, prevID, newID string) error {
	upd := Expr("update or ignore "+bookmarkTable+" set item_id = ? where item_type = ? and item_id = ?",
		newID, r.tableName, prevID)
	_, err := r.executeSQL(ctx, upd)
	return err
}

func (r bookmarkedRepository) cleanBookmarks(ctx context.Context) error {
	del := Delete(bookmarkTable).Where(Eq{"item_type": r.tableName}).Where(Expr("item_id not in (select id from " + r.tableName + ")"))
	c, err := r.executeSQL(ctx, del)
	if err != nil {
		return fmt.Errorf("error cleaning up %s bookmarks: %w", r.tableName, err)
	}
	if c > 0 {
		log.Debug(ctx, "Clean-up bookmarks", "totalDeleted", c, "itemType", r.tableName)
	}
	return nil
}
