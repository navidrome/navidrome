package persistence

import (
	"context"
	"time"

	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
)

type userIdentityRepository struct {
	sqlRepository
}

func newUserIdentityRepository(db DBTX) model.UserIdentityRepository {
	return &userIdentityRepository{newRepository[model.UserIdentity](db, "user_identity", tableConfig{})}
}

func identityKey(pluginID, loginID, subject string) Eq {
	return Eq{"plugin_id": pluginID, "login_id": loginID, "subject": subject}
}

func (r *userIdentityRepository) Get(ctx context.Context, pluginID, loginID, subject string) (*model.UserIdentity, error) {
	ui, err := r.queryOne[model.UserIdentity](ctx, r.newSelect(ctx).Columns("*").Where(identityKey(pluginID, loginID, subject)))
	if err != nil {
		return nil, err
	}
	return &ui, nil
}

func (r *userIdentityRepository) Put(ctx context.Context, ui *model.UserIdentity) error {
	if ui.CreatedAt.IsZero() {
		ui.CreatedAt = time.Now()
	}
	_, err := r.executeSQL(ctx, Insert(r.tableName).Model(ui))
	return err
}

func (r *userIdentityRepository) TouchLogin(ctx context.Context, pluginID, loginID, subject string) error {
	_, err := r.executeSQL(ctx, Update(r.tableName).Set("last_login_at", time.Now()).Where(identityKey(pluginID, loginID, subject)))
	return err
}
