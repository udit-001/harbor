-- +goose Up

-- One TEXT column, one timestamp format. The schema default datetime('now')
-- wrote "2006-01-02 15:04:05" while Go wrote RFC3339Nano
-- "2006-01-02T15:04:05.999Z", so updated_at held two shapes whose byte order is
-- not their time order: "T" sorts above " ", which put every page that was ever
-- updated above every page that was newer but untouched.
--
-- Every writer now emits one fixed-width shape,
-- "2006-01-02 15:04:05.000", which SQLite's strftime('%Y-%m-%d %H:%M:%f')
-- produces exactly. This normalizes the rows already on disk: every shape in
-- use is UTC, so the conversion is a reformat, not a timezone shift.

UPDATE pages SET
    created_at = strftime('%Y-%m-%d %H:%M:%f', created_at),
    updated_at = strftime('%Y-%m-%d %H:%M:%f', updated_at);

UPDATE workspaces SET
    created_at = strftime('%Y-%m-%d %H:%M:%f', created_at);

UPDATE workspace_bindings SET
    created_at = strftime('%Y-%m-%d %H:%M:%f', created_at);

UPDATE tags SET
    created_at = strftime('%Y-%m-%d %H:%M:%f', created_at),
    updated_at = strftime('%Y-%m-%d %H:%M:%f', updated_at);

UPDATE comments SET
    created_at = strftime('%Y-%m-%d %H:%M:%f', created_at),
    updated_at = strftime('%Y-%m-%d %H:%M:%f', updated_at),
    resolved_at = strftime('%Y-%m-%d %H:%M:%f', resolved_at);

-- +goose Down

-- The conversion keeps millisecond precision and drops the rest, so it cannot
-- be reversed. Rolling back restores nothing.

-- +goose StatementBegin
SELECT 1;
-- +goose StatementEnd
