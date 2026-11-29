-- +goose Up
-- The GitHub repository a project belongs to, stored as "owner/repo" (NULL = none).
ALTER TABLE projects ADD COLUMN github_repo TEXT;

-- +goose Down
SELECT 1;
