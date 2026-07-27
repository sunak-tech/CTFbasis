-- name: CreateSSHCredentials :one
INSERT INTO ssh_credentials (instance_id, username, hashed_password, plain_password)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: UpsertSSHCredentials :one
INSERT INTO ssh_credentials (instance_id, username, hashed_password, plain_password)
VALUES ($1, $2, $3, $4)
ON CONFLICT (instance_id) DO UPDATE
SET username = EXCLUDED.username,
    hashed_password = EXCLUDED.hashed_password,
    plain_password = EXCLUDED.plain_password
RETURNING *;

-- name: GetSSHCredentials :one
SELECT * FROM ssh_credentials WHERE instance_id = $1;

-- name: ConsumeSSHPlainPassword :one
UPDATE ssh_credentials
SET plain_password = NULL
WHERE instance_id = $1
RETURNING *;