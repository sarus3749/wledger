-- +goose Up
-- Free text about where a part comes from (order, seller, date, price paid...), kept apart
-- from the technical description.
ALTER TABLE parts ADD COLUMN sourcing TEXT;

-- +goose Down
SELECT 1;
