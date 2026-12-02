-- +goose Up
-- Where an audited action came from: 'web' (a person using the site) or 'api' (a bearer token).
-- Rows written before this migration cannot be told apart and read as 'web'.
ALTER TABLE audit_logs ADD COLUMN source TEXT NOT NULL DEFAULT 'web';

-- +goose Down
SELECT 1;
