-- name: CreateInventorySession :one
INSERT INTO inventory_sessions (scope_container_id, scope_name, user_id)
VALUES (?, ?, ?)
RETURNING id;

-- name: AddInventorySessionBin :exec
INSERT INTO inventory_session_bins (session_id, position, bin_id, bin_name, container_name)
VALUES (?, ?, ?, ?, ?);

-- name: GetInventorySession :one
SELECT * FROM inventory_sessions WHERE id = ?;

-- name: ListInventorySessions :many
SELECT
    s.id,
    s.scope_container_id,
    s.scope_name,
    s.user_id,
    s.started_at,
    s.finished_at,
    CAST((SELECT COUNT(*) FROM inventory_session_bins b WHERE b.session_id = s.id) AS INTEGER) AS total_bins,
    CAST((SELECT COUNT(*) FROM inventory_session_bins b WHERE b.session_id = s.id AND b.status = 'done') AS INTEGER) AS done_bins,
    CAST((SELECT COUNT(*) FROM inventory_session_bins b WHERE b.session_id = s.id AND b.status = 'skipped') AS INTEGER) AS skipped_bins,
    CAST((SELECT COUNT(*) FROM inventory_counts c WHERE c.session_id = s.id AND c.counted <> c.expected) AS INTEGER) AS discrepancies
FROM inventory_sessions s
ORDER BY s.id DESC
LIMIT ?;

-- name: GetInventorySessionBins :many
SELECT * FROM inventory_session_bins WHERE session_id = ? ORDER BY position;

-- name: GetInventorySessionBinAt :one
SELECT * FROM inventory_session_bins WHERE session_id = ? AND position = ?;

-- name: GetFirstPendingInventoryBin :one
SELECT * FROM inventory_session_bins
WHERE session_id = ? AND status = 'pending'
ORDER BY position
LIMIT 1;

-- name: GetNextPendingInventoryBin :one
SELECT * FROM inventory_session_bins
WHERE session_id = ? AND status = 'pending' AND position > ?
ORDER BY position
LIMIT 1;

-- name: SetInventorySessionBinStatus :exec
UPDATE inventory_session_bins SET status = ? WHERE id = ?;

-- name: FinishInventorySession :exec
UPDATE inventory_sessions
SET finished_at = CURRENT_TIMESTAMP
WHERE id = ? AND finished_at IS NULL;

-- name: RecordInventoryCount :exec
INSERT INTO inventory_counts (session_id, bin_id, part_id, part_name, expected, counted)
VALUES (?, ?, ?, ?, ?, ?);

-- name: DeleteInventoryCountsForBin :exec
DELETE FROM inventory_counts WHERE session_id = ? AND bin_id = ?;

-- name: ListInventoryCounts :many
SELECT * FROM inventory_counts WHERE session_id = ? ORDER BY id;

-- name: ListBinStockLines :many
SELECT
    pa.id AS assignment_id,
    pa.quantity,
    p.id AS part_id,
    p.name AS part_name,
    p.part_number,
    p.image_path
FROM part_assignments pa
JOIN parts p ON pa.part_id = p.id
WHERE pa.bin_id = ?
ORDER BY p.name, pa.id;

-- name: ListInventoryBins :many
SELECT
    b.id AS bin_id,
    b.name AS bin_name,
    c.id AS container_id,
    c.name AS container_name
FROM bins b
JOIN containers c ON b.container_id = c.id
WHERE (sqlc.narg('container_id') IS NULL OR b.container_id = sqlc.narg('container_id'))
ORDER BY c.name, b.grid_y, b.grid_x, b.name, b.id;

-- name: ListOtherBinsForPart :many
SELECT
    pa.quantity,
    b.id AS bin_id,
    b.name AS bin_name,
    b.container_id,
    CAST(COALESCE(c.name, '') AS TEXT) AS container_name
FROM part_assignments pa
JOIN bins b ON pa.bin_id = b.id
LEFT JOIN containers c ON b.container_id = c.id
WHERE pa.part_id = ? AND pa.bin_id <> ?
ORDER BY c.name, b.name;
