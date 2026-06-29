-- name: CreateInstance :one
INSERT INTO instances (challenge_id, user_id, expires_at)
VALUES ($1, $2, NOW() + ($3 || ' seconds')::INTERVAL)
RETURNING *;

-- name: GetInstance :one
SELECT * FROM instances WHERE id = $1;

-- name: GetActiveInstanceByUserAndChallenge :one
SELECT * FROM instances
WHERE user_id = $1
  AND challenge_id = $2
  AND phase NOT IN ('terminating', 'terminated');

-- name: ListActiveInstances :many
SELECT * FROM instances
WHERE phase NOT IN ('terminating', 'terminated')
ORDER BY created_at DESC;

-- name: ListInstancesByUser :many
SELECT * FROM instances WHERE user_id = $1 ORDER BY created_at DESC;

-- name: UpdateInstancePhase :one
UPDATE instances SET phase = $2 WHERE id = $1
RETURNING *;

-- name: UpdateInstanceConnection :one
UPDATE instances
SET phase = 'running', conn_type = $2, conn_url = $3, conn_host = $4, conn_port = $5
WHERE id = $1
RETURNING *;

-- name: ListExpiredInstances :many
SELECT * FROM instances
WHERE expires_at < NOW()
  AND phase NOT IN ('terminating', 'terminated');