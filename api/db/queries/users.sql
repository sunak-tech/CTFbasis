-- name: GetUserByUsername :one
SELECT * FROM users WHERE username = $1;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: GetUserByCTFdID :one
SELECT * FROM users WHERE ctfd_user_id = $1;

-- name: CreateUser :one
INSERT INTO users (username, hashed_password, role, ctfd_user_id)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: UpdateUserRole :one
UPDATE users SET role = $2 WHERE id = $1
RETURNING *;

-- name: ListUsers :many
SELECT * FROM users ORDER BY created_at DESC;

-- name: CountUsers :one
SELECT COUNT(*) FROM users;