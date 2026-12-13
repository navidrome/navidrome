-- +goose Up

-- Equal release names sort by album artist, then by the implicit rowid.
DROP INDEX IF EXISTS album_order_album_name;
CREATE INDEX album_order_album_name ON album(order_album_name, order_album_artist_name);

-- Release counts exclude missing albums and the unknown album in the user's libraries.
DROP INDEX IF EXISTS album_name;
CREATE INDEX album_name ON album(name, missing, library_id);

-- Keep the original title index for playlists, whose equal titles follow rowid order.
CREATE INDEX media_file_visible_title ON media_file(missing, order_title, library_id) WHERE missing IS 0;

-- A page can check visibility without reading the full track for each skipped entry.
DROP INDEX IF EXISTS media_file_created_at;
CREATE INDEX media_file_created_at ON media_file(created_at, id, missing, library_id);

-- Counts by artist or genre can check each matching ID without loading its track.
CREATE INDEX media_file_id_missing ON media_file(id, missing);

-- +goose Down

DROP INDEX IF EXISTS media_file_id_missing;
DROP INDEX IF EXISTS media_file_created_at;
CREATE INDEX media_file_created_at ON media_file(created_at, id);
DROP INDEX IF EXISTS media_file_visible_title;
DROP INDEX IF EXISTS album_name;
CREATE INDEX album_name ON album(name);
DROP INDEX IF EXISTS album_order_album_name;
CREATE INDEX album_order_album_name ON album(order_album_name);
