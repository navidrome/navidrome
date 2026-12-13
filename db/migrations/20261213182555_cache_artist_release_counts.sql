-- +goose Up

-- Distinct role counts need the library and release of each credited track.
DROP INDEX IF EXISTS media_file_id_missing;
CREATE INDEX media_file_id_missing ON media_file(id, missing, library_id, album_id);

-- Only track credits contributed to the existing album counts. Several roles or
-- tracks can refer to the same unnamed album, even within a single library.
WITH unnamed AS MATERIALIZED (
    SELECT mf.library_id, mfa.artist_id, mfa.role, mf.album_id
    FROM album a
    JOIN media_file mf ON mf.album_id = a.id
    JOIN media_file_artists mfa ON mfa.media_file_id = mf.id
    WHERE a.name = '[Unknown Album]'
)
UPDATE library_artist AS la
SET stats = (
    SELECT json_group_object(role, json_set(counters, '$.r', max(0, json_extract(counters, '$.a') - excluded)))
    FROM (
        SELECT j.key AS role, j.value AS counters, (
            SELECT count(DISTINCT u.album_id)
            FROM unnamed u
            WHERE u.library_id = la.library_id AND u.artist_id = la.artist_id
              AND (j.key = 'total' OR j.key = u.role
                   OR (j.key = 'maincredit' AND u.role IN ('artist', 'albumartist')))
        ) AS excluded
        FROM json_each(la.stats) j
    )
)
WHERE stats <> '{}';

-- +goose Down

UPDATE library_artist
SET stats = (
    SELECT json_group_object(key, json_remove(value, '$.r'))
    FROM json_each(library_artist.stats)
)
WHERE stats <> '{}';

DROP INDEX IF EXISTS media_file_id_missing;
CREATE INDEX media_file_id_missing ON media_file(id, missing);
