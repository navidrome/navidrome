-- +goose Up
-- Library statistics and the codec and year counts of a user's libraries read every visible track.
-- Only queries that say "NOT missing" can use this index, so it can't change the plan or the order of the others.
CREATE INDEX media_file_stats ON media_file(size, duration, year, codec, missing, library_id) WHERE NOT missing;

-- +goose Down
DROP INDEX IF EXISTS media_file_stats;
