-- +goose Up
-- +goose StatementBegin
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
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
drop table user_identity;
-- +goose StatementEnd
