-- +goose Up
alter table plugin add column restrict_hosts bool not null default false;
alter table plugin add column allowed_hosts varchar not null default '';

-- +goose Down
alter table plugin drop column allowed_hosts;
alter table plugin drop column restrict_hosts;
