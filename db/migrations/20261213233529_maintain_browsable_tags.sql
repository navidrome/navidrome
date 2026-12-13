-- +goose Up
-- +goose StatementBegin

-- Older development databases have a view that prevents SQLite from renaming a replacement media_file table.
DROP TRIGGER IF EXISTS browse_tag_after_update;
DROP TRIGGER IF EXISTS browse_tag_before_update;
DROP TRIGGER IF EXISTS browse_tag_delete;
DROP TRIGGER IF EXISTS browse_tag_insert;
DROP VIEW IF EXISTS media_file_browse_tag;

CREATE TRIGGER browse_tag_insert AFTER INSERT ON media_file
WHEN NEW.missing = 0 AND EXISTS (SELECT 1 FROM browse_tag)
BEGIN
    INSERT INTO browse_tag_value (tag_name, tag_value, library_id, track_count)
    SELECT DISTINCT t.key, v.value ->> '$.value', NEW.library_id, 1
    FROM json_each(NEW.tags) t JOIN json_each(t.value) v
    WHERE t.key IN (SELECT name FROM browse_tag)
    ON CONFLICT (tag_name, tag_value, library_id) DO UPDATE SET track_count = track_count + 1;
END;

CREATE TRIGGER browse_tag_delete BEFORE DELETE ON media_file
WHEN OLD.missing = 0 AND EXISTS (SELECT 1 FROM browse_tag)
BEGIN
    UPDATE browse_tag_value SET track_count = track_count - 1
    WHERE library_id = OLD.library_id AND (tag_name, tag_value) IN (
        SELECT t.key, v.value ->> '$.value'
        FROM json_each(OLD.tags) t JOIN json_each(t.value) v
        WHERE t.key IN (SELECT name FROM browse_tag)
    );
END;

CREATE TRIGGER browse_tag_before_update BEFORE UPDATE OF tags, missing, library_id ON media_file
WHEN OLD.missing = 0 AND (NEW.missing OR OLD.tags IS NOT NEW.tags OR OLD.library_id IS NOT NEW.library_id)
    AND EXISTS (SELECT 1 FROM browse_tag)
BEGIN
    UPDATE browse_tag_value SET track_count = track_count - 1
    WHERE library_id = OLD.library_id AND (tag_name, tag_value) IN (
        SELECT t.key, v.value ->> '$.value'
        FROM json_each(OLD.tags) t JOIN json_each(t.value) v
        WHERE t.key IN (SELECT name FROM browse_tag)
    );
END;

CREATE TRIGGER browse_tag_after_update AFTER UPDATE OF tags, missing, library_id ON media_file
WHEN NEW.missing = 0 AND (OLD.missing OR OLD.tags IS NOT NEW.tags OR OLD.library_id IS NOT NEW.library_id)
    AND EXISTS (SELECT 1 FROM browse_tag)
BEGIN
    INSERT INTO browse_tag_value (tag_name, tag_value, library_id, track_count)
    SELECT DISTINCT t.key, v.value ->> '$.value', NEW.library_id, 1
    FROM json_each(NEW.tags) t JOIN json_each(t.value) v
    WHERE t.key IN (SELECT name FROM browse_tag)
    ON CONFLICT (tag_name, tag_value, library_id) DO UPDATE SET track_count = track_count + 1;
END;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TRIGGER browse_tag_after_update;
DROP TRIGGER browse_tag_before_update;
DROP TRIGGER browse_tag_delete;
DROP TRIGGER browse_tag_insert;
-- +goose StatementEnd
