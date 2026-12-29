-- +goose Up
-- Finds the starred items of a user without reading their other annotations or looking up each item.
CREATE INDEX annotation_user_starred ON annotation(user_id, item_type, starred, item_id);

-- +goose Down
DROP INDEX IF EXISTS annotation_user_starred;
