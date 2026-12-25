-- Microsoft 365 sign-in for WebDAV, FTP and SFTP: the refresh token that
-- lets Portwell ask Entra ID whether a user may still sign in, and app
-- passwords that only work while the answer is yes.
CREATE TABLE IF NOT EXISTS entra_links (
    user_id       TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    refresh_token TEXT NOT NULL,               -- sealed with secret.key
    status        TEXT NOT NULL DEFAULT 'ok',  -- ok | reauth
    reason        TEXT NOT NULL DEFAULT '',
    checked_at    TIMESTAMP NOT NULL,          -- last time Entra ID said yes
    linked_at     TIMESTAMP NOT NULL,          -- last web sign-in
    updated_at    TIMESTAMP NOT NULL
);
ALTER TABLE app_passwords ADD COLUMN linked BOOLEAN NOT NULL DEFAULT FALSE;
