-- +goose Up

-- A page's index text (pages.body_text) is derived from its stored file, and
-- the derivation changes when extraction improves. Nothing recorded which
-- derivation produced a page's text, so a fix to extraction only helped pages
-- imported afterwards: excalidraw pages kept their empty bodies, and pages
-- extracted by the old HTML shaper kept their glued words, until someone ran
-- `harbor search --rebuild-index --force`, which threw every body away first.
--
-- Recording the revision lets the index heal itself: a page whose revision is
-- behind the current one is re-derived from its file, in place, keeping its old
-- text if the file cannot be re-read. 0 means "not produced by this extraction",
-- which is the right answer for every row that exists before this migration.

ALTER TABLE pages ADD COLUMN index_rev INTEGER NOT NULL DEFAULT 0;

-- +goose Down

ALTER TABLE pages DROP COLUMN index_rev;
