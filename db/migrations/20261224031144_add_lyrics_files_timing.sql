-- +goose Up
-- lyrics_files was a list of names, and is now an object of name to timing. Folders that have lyrics files need
-- another scan to read the timing: NULL means "not scanned", and the empty hash makes the next scan visit them.
update folder
set lyrics_files = case when lyrics_files = '[]' then '{}' end,
    hash         = case when lyrics_files = '[]' then hash else '' end
where lyrics_files is not null;

-- +goose Down
update folder
set lyrics_files = case when lyrics_files = '{}' then '[]' end,
    hash         = case when lyrics_files = '{}' then hash else '' end
where lyrics_files is not null;
