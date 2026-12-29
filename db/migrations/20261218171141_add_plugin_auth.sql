-- +goose Up
create table user_identity (
	plugin_id varchar not null,
	login_id varchar not null,
	subject varchar not null,
	user_id varchar not null references user(id) on delete cascade,
	created_at integer not null,
	last_login_at integer,
	primary key (plugin_id, login_id, subject)
);
create index user_identity_user_id on user_identity(user_id);
alter table plugin add column link_by_username bool not null default false;
alter table plugin add column create_users bool not null default false;

-- +goose Down
alter table plugin drop column create_users;
alter table plugin drop column link_by_username;
drop table user_identity;
