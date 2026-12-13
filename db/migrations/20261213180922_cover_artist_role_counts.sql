-- +goose Up

-- Distinct role counts need the library and release of each credited track.
DROP INDEX IF EXISTS media_file_id_missing;
CREATE INDEX media_file_id_missing ON media_file(id, missing, library_id, album_id);

-- +goose Down

DROP INDEX IF EXISTS media_file_id_missing;
CREATE INDEX media_file_id_missing ON media_file(id, missing);
