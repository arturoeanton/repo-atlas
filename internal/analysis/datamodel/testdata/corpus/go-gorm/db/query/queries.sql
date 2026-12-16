-- name: GetOrder :one
SELECT * FROM orders
WHERE id = $1 LIMIT 1;

-- name: ListOrdersByUser :many
SELECT id, total, status FROM orders
WHERE user_id = $1
ORDER BY id;

-- name: DeleteDrafts :exec
DELETE FROM orders WHERE status = 'draft';

-- name: TouchAudit :exec
UPDATE audit_log SET event = 'seen';
