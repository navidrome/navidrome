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

CREATE VIEW media_file_browse_tag AS
SELECT mf.rowid AS track_rowid, t.key AS tag_name, v.value ->> '$.value' AS tag_value, mf.library_id
FROM media_file mf
JOIN json_each(mf.tags) t
-- Keep each track outermost so SQLite iterates its tag keys once.
CROSS JOIN browse_tag b ON b.name = t.key
JOIN json_each(t.value) v
WHERE mf.missing = 0;

CREATE TRIGGER browse_tag_insert AFTER INSERT ON media_file
WHEN NEW.missing = 0 AND EXISTS (SELECT 1 FROM browse_tag)
BEGIN
    INSERT INTO browse_tag_value (tag_name, tag_value, library_id, track_count)
    SELECT DISTINCT tag_name, tag_value, library_id, 1 FROM media_file_browse_tag WHERE track_rowid = NEW.rowid
    ON CONFLICT (tag_name, tag_value, library_id) DO UPDATE SET track_count = track_count + 1;
END;

CREATE TRIGGER browse_tag_delete BEFORE DELETE ON media_file
WHEN OLD.missing = 0 AND EXISTS (SELECT 1 FROM browse_tag)
BEGIN
    UPDATE browse_tag_value SET track_count = track_count - 1
    WHERE library_id = OLD.library_id AND (tag_name, tag_value) IN (
        SELECT tag_name, tag_value FROM media_file_browse_tag WHERE track_rowid = OLD.rowid
    );
END;

CREATE TRIGGER browse_tag_before_update BEFORE UPDATE OF tags, missing, library_id ON media_file
WHEN OLD.missing = 0 AND (NEW.missing OR OLD.tags IS NOT NEW.tags OR OLD.library_id IS NOT NEW.library_id)
    AND EXISTS (SELECT 1 FROM browse_tag)
BEGIN
    UPDATE browse_tag_value SET track_count = track_count - 1
    WHERE library_id = OLD.library_id AND (tag_name, tag_value) IN (
        SELECT tag_name, tag_value FROM media_file_browse_tag WHERE track_rowid = OLD.rowid
    );
END;

CREATE TRIGGER browse_tag_after_update AFTER UPDATE OF tags, missing, library_id ON media_file
WHEN NEW.missing = 0 AND (OLD.missing OR OLD.tags IS NOT NEW.tags OR OLD.library_id IS NOT NEW.library_id)
    AND EXISTS (SELECT 1 FROM browse_tag)
BEGIN
    INSERT INTO browse_tag_value (tag_name, tag_value, library_id, track_count)
    SELECT DISTINCT tag_name, tag_value, library_id, 1 FROM media_file_browse_tag WHERE track_rowid = NEW.rowid
    ON CONFLICT (tag_name, tag_value, library_id) DO UPDATE SET track_count = track_count + 1;
END;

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
DROP TRIGGER browse_tag_after_update;
DROP TRIGGER browse_tag_before_update;
DROP TRIGGER browse_tag_delete;
DROP TRIGGER browse_tag_insert;
DROP VIEW media_file_browse_tag;
DROP TABLE browse_tag_value;
DROP TABLE browse_tag;
-- +goose StatementEnd
