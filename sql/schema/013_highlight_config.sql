-- +goose Up
-- JSON document describing how drawers are lit (states, colours, patterns); NULL = defaults.
ALTER TABLE settings ADD COLUMN highlight_json TEXT;

-- +goose Down
SELECT 1;
