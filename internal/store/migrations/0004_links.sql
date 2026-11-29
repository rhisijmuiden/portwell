-- Phase 3: sharing links from the web file manager.
CREATE TABLE IF NOT EXISTS share_links (
    id            TEXT PRIMARY KEY,
    token_hash    TEXT NOT NULL UNIQUE,           -- sha256 of the token in the URL
    token_sealed  TEXT NOT NULL DEFAULT '',       -- the token, encrypted, so the owner can copy it again
    user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    path          TEXT NOT NULL,                  -- path in the owner's view
    is_dir        BOOLEAN NOT NULL DEFAULT FALSE,
    allow_upload  BOOLEAN NOT NULL DEFAULT FALSE,
    password_hash TEXT NOT NULL DEFAULT '',
    expires_at    TIMESTAMP,
    max_downloads INTEGER NOT NULL DEFAULT 0,     -- 0 = unlimited
    downloads     INTEGER NOT NULL DEFAULT 0,
    created_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_used_at  TIMESTAMP
);
CREATE INDEX IF NOT EXISTS share_links_user ON share_links(user_id);
