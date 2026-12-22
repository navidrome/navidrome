-- +goose Up
alter table plugin add column sqlite_max_size integer not null default 0;

-- +goose Down
alter table plugin drop column sqlite_max_size;
