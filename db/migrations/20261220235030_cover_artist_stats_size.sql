-- +goose Up
-- Artist stats need the file size for every credited track.
DROP INDEX IF EXISTS media_file_id_missing;
CREATE INDEX media_file_id_missing ON media_file(id, missing, library_id, album_id, size);

-- +goose Down
DROP INDEX IF EXISTS media_file_id_missing;
CREATE INDEX media_file_id_missing ON media_file(id, missing, library_id, album_id);
