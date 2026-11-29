-- +goose Up
-- A stock count ("inventory") walks through bins one at a time. The plan (ordered bins)
-- and every counted line are stored so a session can be resumed after a reload and its
-- result reviewed later. Names are copied because bins can be renamed or deleted later.
CREATE TABLE IF NOT EXISTS inventory_sessions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    scope_container_id INTEGER,
    scope_name TEXT NOT NULL DEFAULT '',
    user_id INTEGER,
    started_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    finished_at DATETIME,
    FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS inventory_session_bins (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id INTEGER NOT NULL,
    position INTEGER NOT NULL,
    bin_id INTEGER NOT NULL,
    bin_name TEXT NOT NULL,
    container_name TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'done', 'skipped')),
    UNIQUE(session_id, position),
    FOREIGN KEY(session_id) REFERENCES inventory_sessions(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS inventory_counts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id INTEGER NOT NULL,
    bin_id INTEGER NOT NULL,
    part_id INTEGER,
    part_name TEXT NOT NULL,
    expected INTEGER NOT NULL,
    counted INTEGER NOT NULL,
    counted_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY(session_id) REFERENCES inventory_sessions(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_inventory_counts_session ON inventory_counts(session_id);

-- +goose Down
SELECT 1;
