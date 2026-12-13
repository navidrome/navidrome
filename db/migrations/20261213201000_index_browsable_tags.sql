-- +goose Up
-- +goose StatementBegin

CREATE TABLE browse_tag (
    name TEXT PRIMARY KEY
) WITHOUT ROWID;

-- A shared tag id folds case, but exact custom tag filters distinguish case variants.
CREATE TABLE browse_tag_value (
    tag_name TEXT NOT NULL,
    tag_value TEXT NOT NULL,
    library_id INTEGER NOT NULL,
    track_count INTEGER NOT NULL,
    id TEXT,
    PRIMARY KEY (tag_name, tag_value, library_id)
) WITHOUT ROWID;

CREATE TRIGGER browse_tag_unused AFTER UPDATE OF track_count ON browse_tag_value
WHEN NEW.track_count = 0
BEGIN
    DELETE FROM browse_tag_value
    WHERE tag_name = NEW.tag_name AND tag_value = NEW.tag_value AND library_id = NEW.library_id;
END;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TRIGGER browse_tag_unused;
DROP TABLE browse_tag_value;
DROP TABLE browse_tag;
-- +goose StatementEnd
