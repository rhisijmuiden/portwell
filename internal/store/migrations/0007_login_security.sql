-- Login security: two-factor authentication (TOTP) for local accounts and
-- bandwidth limits per user and per group. IP rules and brute-force
-- settings live in the settings table (key "security").
CREATE TABLE IF NOT EXISTS user_mfa (
    user_id    TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    secret     TEXT NOT NULL,                 -- TOTP secret, encrypted
    enabled    BOOLEAN NOT NULL DEFAULT FALSE,
    last_step  BIGINT NOT NULL DEFAULT 0,     -- last accepted time step (replay protection)
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    enabled_at TIMESTAMP
);

CREATE TABLE IF NOT EXISTS user_recovery_codes (
    id        TEXT PRIMARY KEY,
    user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    used_at   TIMESTAMP
);
CREATE INDEX IF NOT EXISTS user_recovery_codes_user ON user_recovery_codes(user_id);

CREATE TABLE IF NOT EXISTS user_bandwidth (
    user_id   TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    up_kbps   INTEGER NOT NULL DEFAULT 0,     -- 0 = no limit
    down_kbps INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS group_bandwidth (
    group_id  TEXT PRIMARY KEY REFERENCES user_groups(id) ON DELETE CASCADE,
    up_kbps   INTEGER NOT NULL DEFAULT 0,
    down_kbps INTEGER NOT NULL DEFAULT 0
);
