-- +goose Up
ALTER TABLE plugin ADD COLUMN leftover_data BOOL NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE plugin DROP COLUMN leftover_data;
