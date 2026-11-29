-- +goose Up
-- Visual size of a bin in its rack grid (like colspan/rowspan). Independent from
-- `width`, which is the number of LEDs lit for the bin.
ALTER TABLE bins ADD COLUMN col_span INTEGER NOT NULL DEFAULT 1;
ALTER TABLE bins ADD COLUMN row_span INTEGER NOT NULL DEFAULT 1;
-- Dashboard option: show a bin's contents when hovering it.
ALTER TABLE settings ADD COLUMN dashboard_bin_hover BOOLEAN NOT NULL DEFAULT 0;

-- +goose Down
SELECT 1;
