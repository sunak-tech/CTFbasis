-- +goose Up

ALTER TABLE users ADD COLUMN ctfd_user_id BIGINT UNIQUE;

-- +goose Down

ALTER TABLE users DROP COLUMN ctfd_user_id;
