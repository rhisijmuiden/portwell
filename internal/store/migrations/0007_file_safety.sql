-- Storage quotas, recycle bin, file versions, quarantine and upload
-- request links.
CREATE TABLE IF NOT EXISTS quotas (
    scope       TEXT NOT NULL,   -- user | group | share
    subject_id  TEXT NOT NULL,
    limit_bytes BIGINT NOT NULL, -- 0 = unlimited (a user entry overrides the groups)
    PRIMARY KEY (scope, subject_id)
);

CREATE TABLE IF NOT EXISTS quota_usage (
    scope_key  TEXT PRIMARY KEY, -- user:<id> | share:<id>
    bytes      BIGINT NOT NULL DEFAULT 0,
    scanned_at TIMESTAMP,
    warned_at  TIMESTAMP         -- last near-full mail; cleared when usage drops
);

-- Deleted files (kind trash) and infected uploads (kind quarantine), kept
-- in /.portwell on the same storage backend.
CREATE TABLE IF NOT EXISTS recycle_bin (
    id         TEXT PRIMARY KEY,
    kind       TEXT NOT NULL DEFAULT 'trash',
    backend_id TEXT NOT NULL,
    path       TEXT NOT NULL,              -- original location on the backend
    stored     TEXT NOT NULL,              -- where it is kept now
    is_dir     BOOLEAN NOT NULL DEFAULT FALSE,
    size       BIGINT NOT NULL DEFAULT 0,
    user_id    TEXT NOT NULL DEFAULT '',
    username   TEXT NOT NULL DEFAULT '',
    detail     TEXT NOT NULL DEFAULT '',   -- virus name for quarantine
    deleted_at TIMESTAMP NOT NULL
);
CREATE INDEX IF NOT EXISTS recycle_bin_backend ON recycle_bin(backend_id, kind);
CREATE INDEX IF NOT EXISTS recycle_bin_deleted ON recycle_bin(deleted_at);

CREATE TABLE IF NOT EXISTS file_versions (
    id         TEXT PRIMARY KEY,
    backend_id TEXT NOT NULL,
    path       TEXT NOT NULL,              -- the file on the backend
    stored     TEXT NOT NULL,              -- the kept content
    size       BIGINT NOT NULL DEFAULT 0,
    mod_time   TIMESTAMP NOT NULL,
    user_id    TEXT NOT NULL DEFAULT '',   -- who replaced it
    username   TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL
);
CREATE INDEX IF NOT EXISTS file_versions_path ON file_versions(backend_id, path);
CREATE INDEX IF NOT EXISTS file_versions_created ON file_versions(created_at);

-- Upload request links: an outside party uploads files without seeing
-- the folder.
ALTER TABLE share_links ADD COLUMN kind TEXT NOT NULL DEFAULT 'share';
ALTER TABLE share_links ADD COLUMN title TEXT NOT NULL DEFAULT '';
ALTER TABLE share_links ADD COLUMN message TEXT NOT NULL DEFAULT '';
ALTER TABLE share_links ADD COLUMN notify BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE share_links ADD COLUMN require_name BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE share_links ADD COLUMN uploads INTEGER NOT NULL DEFAULT 0;
ALTER TABLE share_links ADD COLUMN max_uploads INTEGER NOT NULL DEFAULT 0;
