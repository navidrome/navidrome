package persistence

import (
	"context"

	"github.com/deluan/rest"
	. "github.com/navidrome/navidrome/db/sqlb"
)

// ownedRepository is for a table with a user_id column, where non-admins only reach their own rows.
type ownedRepository struct {
	restfulRepository
}

// ownerFilter returns the predicate restricting access to rows owned by the logged-in user, for
// tables with a user_id column. It returns nil for admins and for headless/system contexts (invalid
// user), meaning "no ownership restriction". Callers should skip the WHERE clause when it is nil.
//
// The predicate uses an unqualified user_id, so it only works on queries where that column is
// unambiguous (no join introducing a second user_id).
func (r ownedRepository) ownerFilter(ctx context.Context) Sqlizer {
	if usr := loggedUser(ctx); !usr.IsAdmin && usr.ID != invalidUserId {
		return Eq{"user_id": usr.ID}
	}
	return nil
}

// addRestriction combines an optional caller predicate with the ownership filter, producing the
// WHERE clause for owner-scoped reads. For admins and headless contexts ownerFilter() is nil and
// only the caller's predicate (if any) remains.
func (r ownedRepository) addRestriction(ctx context.Context, sql ...Sqlizer) Sqlizer {
	s := And{}
	if len(sql) > 0 {
		s = append(s, sql[0])
	}
	if owner := r.ownerFilter(ctx); owner != nil {
		s = append(s, owner)
	}
	return s
}

// writeAccess says who may change a row in a table with a user_id column.
type writeAccess int

const (
	ownerOrAdmin writeAccess = iota // admins may write any row
	ownerOnly                       // even admins may only write their own rows
)

// ownedRow matches the row rowID only if the logged-in user may write it under access.
func (r ownedRepository) ownedRow(ctx context.Context, rowID string, access writeAccess) Sqlizer {
	if access == ownerOnly {
		return And{Eq{"id": rowID}, Eq{"user_id": loggedUser(ctx).ID}}
	}
	return r.addRestriction(ctx, Eq{"id": rowID})
}

// updateOwned performs an atomic, ownership-restricted update of the row identified by id, for
// repositories whose table has a user_id column. Non-admins can only update rows they own: the
// ownership predicate is part of the UPDATE's WHERE clause, so a row owned by another user simply
// does not match and no write happens. The models tag user_id noupdate, so no caller (admin included)
// can reassign a row to a different owner via an update. Unlike put, it never falls through to an
// INSERT, so a non-matching id never creates a row.
//
// When the update matches no row it classifies the failure: if the row exists but is owned by
// another user it returns rest.ErrPermissionDenied, otherwise rest.ErrNotFound. The write itself is
// still atomic; the extra lookup happens only on the failure path (count == 0), where no write
// occurred, so there is no TOCTOU on the update.
func (r ownedRepository) updateOwned[T any](ctx context.Context, id string, m *T, colsToUpdate ...string) error {
	upd := Update(r.tableName).Model(m, colsToUpdate...).Set("id", id).Where(r.ownedRow(ctx, id, ownerOrAdmin))
	return r.runRowWrite(ctx, id, upd)
}

// updateOwnedRow sets values on the row rowID if the logged-in user may write it under access.
func (r ownedRepository) updateOwnedRow(ctx context.Context, rowID string, access writeAccess, values map[SQL]any) error {
	return r.runRowWrite(ctx, rowID, Update(r.tableName).SetMap(values).Where(r.ownedRow(ctx, rowID, access)))
}

// deleteOwned performs an atomic, ownership-restricted delete of the row identified by id, for
// repositories whose table has a user_id column. Non-admins can only delete rows they own: the
// ownership predicate is part of the DELETE's WHERE clause, so a row owned by another user simply
// does not match and is left untouched. The failure path mirrors updateOwned (see
// classifyOwnedWriteMiss), so there is no TOCTOU on the delete.
func (r ownedRepository) deleteOwned(ctx context.Context, id string) error {
	return r.runRowWrite(ctx, id, Delete(r.tableName).Where(r.ownedRow(ctx, id, ownerOrAdmin)))
}

func (r ownedRepository) deleteOwnedAll(ctx context.Context, ids ...string) error {
	for _, id := range ids {
		if err := r.deleteOwned(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// runRowWrite executes q, a write already filtered by ownedRow(rowID, …), and classifies a miss.
func (r ownedRepository) runRowWrite(ctx context.Context, rowID string, q Sqlizer) error {
	count, err := r.executeSQL(ctx, q)
	if err != nil {
		return err
	}
	if count == 0 {
		return r.classifyOwnedWriteMiss(ctx, rowID)
	}
	return nil
}

// classifyOwnedWriteMiss explains why an ownership-filtered write (updateOwned/deleteOwned) matched
// no row: rest.ErrPermissionDenied if the row exists but is owned by another user, otherwise
// rest.ErrNotFound. It runs only on the failure path (count == 0), where no write occurred.
func (r ownedRepository) classifyOwnedWriteMiss(ctx context.Context, id string) error {
	exists, err := r.exists(ctx, Eq{"id": id})
	if err != nil {
		return err
	}
	if exists {
		return rest.ErrPermissionDenied
	}
	return rest.ErrNotFound
}
