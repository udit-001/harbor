-- +goose Up

-- Workspace folder ownership. Harbor deletes only the folders it created, so
-- the create path records that fact here: 1 when harbor made the directory,
-- 0 when it adopted a folder that already existed (--dir pointing at a
-- project). Rows written before this column default to 0, which makes their
-- folders adopted; internal/workspaces still recognizes the managed
-- workspaces/<name> path structurally for those.

ALTER TABLE workspaces ADD COLUMN created_by_harbor INTEGER NOT NULL DEFAULT 0;

-- +goose Down

ALTER TABLE workspaces DROP COLUMN created_by_harbor;
