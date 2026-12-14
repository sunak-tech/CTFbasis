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

-- name: ListNonTerminatedInstances :many
SELECT * FROM instances
WHERE phase != 'terminated'
ORDER BY created_at DESC;

-- name: ListInstancesByUser :many
SELECT * FROM instances WHERE user_id = $1 ORDER BY created_at DESC;

-- name: ListAllInstances :many
SELECT * FROM instances ORDER BY created_at DESC;

-- name: ListInstancesByChallenge :many
SELECT * FROM instances WHERE challenge_id = $1 ORDER BY created_at DESC;

-- name: DeleteInstancesByChallenge :exec
DELETE FROM instances WHERE challenge_id = $1;

-- name: CountRunningInstances :one
SELECT COUNT(*) FROM instances WHERE phase = 'running';

-- name: CountActiveInstancesByUser :one
SELECT COUNT(*) FROM instances
WHERE user_id = $1
  AND phase NOT IN ('terminating', 'terminated');

-- name: CountAllActiveInstances :one
SELECT COUNT(*) FROM instances
WHERE phase NOT IN ('terminating', 'terminated');

-- name: CountInstancesByChallengeType :many
SELECT c.type AS challenge_type, COUNT(i.id) AS count
FROM instances i
JOIN challenges c ON c.id = i.challenge_id
WHERE i.phase NOT IN ('terminating', 'terminated')
GROUP BY c.type;

-- name: UpdateInstancePhase :one
UPDATE instances
SET phase = $2,
    terminating_at = CASE WHEN $2::text = 'terminating' THEN NOW() ELSE terminating_at END
WHERE id = $1
RETURNING *;

-- name: UpdateInstanceConnection :one
UPDATE instances
SET phase = 'running', conn_type = $2, conn_url = $3, conn_host = $4, conn_port = $5
WHERE id = $1
RETURNING *;

-- name: ListExpiredInstances :many
SELECT * FROM instances
WHERE (expires_at < NOW() AND phase NOT IN ('terminating', 'terminated'))
   OR (phase = 'terminating' AND (terminating_at IS NULL OR terminating_at < NOW() - INTERVAL '2 minutes'));