-- Personal folders: a path on a storage backend that an admin assigns
-- directly to one user, with that user's permissions, without a share or
-- a group.
CREATE TABLE IF NOT EXISTS user_folders (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,              -- top-level folder the user sees
    backend_id TEXT NOT NULL REFERENCES storage_backends(id),
    path       TEXT NOT NULL,
    perms      TEXT NOT NULL,              -- read,write,delete
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (user_id, name)
);
CREATE INDEX IF NOT EXISTS user_folders_backend ON user_folders(backend_id);
