-- +goose Up
ALTER TABLE plugin ADD COLUMN link_by_username BOOL NOT NULL DEFAULT false;
ALTER TABLE plugin ADD COLUMN create_users BOOL NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE plugin DROP COLUMN create_users;
ALTER TABLE plugin DROP COLUMN link_by_username;
