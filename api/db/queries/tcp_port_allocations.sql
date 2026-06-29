-- name: AllocateTCPPort :one
INSERT INTO tcp_port_allocations (instance_id, port)
VALUES ($1, $2)
RETURNING *;

-- name: GetAllocatedPort :one
SELECT port FROM tcp_port_allocations WHERE instance_id = $1;

-- name: ListAllocatedPorts :many
SELECT port FROM tcp_port_allocations;

-- name: ReleasePort :exec
DELETE FROM tcp_port_allocations WHERE instance_id = $1;