-- +goose Up
-- +goose StatementBegin

-- Deleting a track cascades to scrobbles, and moving a track rewrites its playlist and scrobble rows.
-- Without these, each of those scans the whole table once per track.
create index if not exists scrobbles_media_file_id on scrobbles(media_file_id);
create index if not exists playlist_tracks_media_file_id on playlist_tracks(media_file_id);

-- Only usable with PreferSortTags, which almost no install enables.
drop index if exists album_sort_name;
drop index if exists album_sort_album_artist_name;
drop index if exists artist_sort_name;

-- Only smart playlist date rules used these. They span every user, so wide date windows ran slower
-- with them than through the per-user unique key.
drop index if exists annotation_play_date;
drop index if exists annotation_starred_at;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
drop index if exists scrobbles_media_file_id;
drop index if exists playlist_tracks_media_file_id;

create index if not exists album_sort_name
    on album (coalesce(nullif(sort_album_name,''),order_album_name) collate NOCASE);
create index if not exists album_sort_album_artist_name
    on album (coalesce(nullif(sort_album_artist_name,''),order_album_artist_name) collate NOCASE);
create index if not exists artist_sort_name
    on artist (coalesce(nullif(sort_artist_name,''),order_artist_name) collate NOCASE);
create index if not exists annotation_play_date on annotation (play_date);
create index if not exists annotation_starred_at on annotation (starred_at);
-- +goose StatementEnd
