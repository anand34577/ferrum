-- +goose Up
-- What a non-administrator may do. default_access applies to every
-- connection without a row of its own in user_connection_access. Levels:
-- none, viewer, operator, manager (internal/auth/access.go).
--
-- 'viewer' is what every non-administrator could do before this existed.
-- The rbac_user_roles assignments are deliberately not converted: they were
-- labels without any effect, and an upgrade must not turn a label into the
-- right to act on somebody's servers.
ALTER TABLE users ADD COLUMN default_access TEXT NOT NULL DEFAULT 'viewer';

CREATE TABLE user_connection_access (
    user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    connection_id TEXT NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
    level         TEXT NOT NULL,
    PRIMARY KEY (user_id, connection_id)
);

-- +goose Down
DROP TABLE user_connection_access;
ALTER TABLE users DROP COLUMN default_access;
