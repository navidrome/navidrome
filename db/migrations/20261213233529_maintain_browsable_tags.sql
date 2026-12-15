-- +goose Up
-- +goose StatementBegin

CREATE TABLE browse_tag (
    name TEXT PRIMARY KEY
) WITHOUT ROWID;

-- One row per stored tag id, which folds case: tag_value keeps the smallest spelling seen in the library.
CREATE TABLE browse_tag_value (
    tag_name TEXT NOT NULL,
    id TEXT NOT NULL,
    library_id INTEGER NOT NULL,
    tag_value TEXT NOT NULL,
    track_count INTEGER NOT NULL,
    PRIMARY KEY (tag_name, id, library_id)
) WITHOUT ROWID;

CREATE TRIGGER browse_tag_insert AFTER INSERT ON media_file
WHEN NEW.missing = 0 AND EXISTS (SELECT 1 FROM browse_tag)
BEGIN
    INSERT INTO browse_tag_value (tag_name, id, library_id, tag_value, track_count)
    SELECT t.key, v.value ->> '$.id', NEW.library_id, min(v.value ->> '$.value'), 1
    FROM json_each(NEW.tags) t JOIN json_each(t.value) v
    WHERE t.key IN (SELECT name FROM browse_tag)
    GROUP BY t.key, v.value ->> '$.id'
    ON CONFLICT (tag_name, id, library_id) DO UPDATE
        SET track_count = track_count + 1, tag_value = min(tag_value, excluded.tag_value);
END;

CREATE TRIGGER browse_tag_delete BEFORE DELETE ON media_file
WHEN OLD.missing = 0 AND EXISTS (SELECT 1 FROM browse_tag)
BEGIN
    UPDATE browse_tag_value SET track_count = track_count - 1
    WHERE library_id = OLD.library_id AND (tag_name, id) IN (
        SELECT t.key, v.value ->> '$.id'
        FROM json_each(OLD.tags) t JOIN json_each(t.value) v
        WHERE t.key IN (SELECT name FROM browse_tag)
    );
END;

CREATE TRIGGER browse_tag_before_update BEFORE UPDATE OF tags, missing, library_id ON media_file
WHEN OLD.missing = 0 AND (NEW.missing OR OLD.tags IS NOT NEW.tags OR OLD.library_id IS NOT NEW.library_id)
    AND EXISTS (SELECT 1 FROM browse_tag)
BEGIN
    UPDATE browse_tag_value SET track_count = track_count - 1
    WHERE library_id = OLD.library_id AND (tag_name, id) IN (
        SELECT t.key, v.value ->> '$.id'
        FROM json_each(OLD.tags) t JOIN json_each(t.value) v
        WHERE t.key IN (SELECT name FROM browse_tag)
    );
END;

CREATE TRIGGER browse_tag_after_update AFTER UPDATE OF tags, missing, library_id ON media_file
WHEN NEW.missing = 0 AND (OLD.missing OR OLD.tags IS NOT NEW.tags OR OLD.library_id IS NOT NEW.library_id)
    AND EXISTS (SELECT 1 FROM browse_tag)
BEGIN
    INSERT INTO browse_tag_value (tag_name, id, library_id, tag_value, track_count)
    SELECT t.key, v.value ->> '$.id', NEW.library_id, min(v.value ->> '$.value'), 1
    FROM json_each(NEW.tags) t JOIN json_each(t.value) v
    WHERE t.key IN (SELECT name FROM browse_tag)
    GROUP BY t.key, v.value ->> '$.id'
    ON CONFLICT (tag_name, id, library_id) DO UPDATE
        SET track_count = track_count + 1, tag_value = min(tag_value, excluded.tag_value);
END;

CREATE TRIGGER browse_tag_unused AFTER UPDATE OF track_count ON browse_tag_value
WHEN NEW.track_count = 0
BEGIN
    DELETE FROM browse_tag_value
    WHERE tag_name = NEW.tag_name AND id = NEW.id AND library_id = NEW.library_id;
END;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TRIGGER browse_tag_after_update;
DROP TRIGGER browse_tag_before_update;
DROP TRIGGER browse_tag_delete;
DROP TRIGGER browse_tag_insert;
DROP TRIGGER browse_tag_unused;
DROP TABLE browse_tag_value;
DROP TABLE browse_tag;
-- +goose StatementEnd
