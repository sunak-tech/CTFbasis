-- name: ListPublishedChallenges :many
SELECT * FROM challenges WHERE published = true ORDER BY created_at DESC;

-- name: ListChallengesByAuthor :many
SELECT * FROM challenges WHERE author_id = $1 ORDER BY created_at DESC;

-- name: ListAllChallenges :many
SELECT * FROM challenges ORDER BY created_at DESC;

-- name: GetChallenge :one
SELECT * FROM challenges WHERE id = $1;

-- name: CreateChallenge :one
INSERT INTO challenges (title, description, category, difficulty, author_id, type)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: UpdateChallengeArtifact :one
UPDATE challenges
SET image = $2, internal_port = $3, compose_hash = $4, updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: UpdateChallengeResources :one
UPDATE challenges
SET resource_cpu = $2, resource_memory = $3, ttl_seconds = $4, updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: PublishChallenge :one
UPDATE challenges SET published = true, updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: UnpublishChallenge :one
UPDATE challenges SET published = false, updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: DeleteChallenge :exec
DELETE FROM challenges WHERE id = $1;