-- +goose Up
ALTER TABLE settings ADD COLUMN currency TEXT NOT NULL DEFAULT 'USD';

-- +goose Down
SELECT 1;
