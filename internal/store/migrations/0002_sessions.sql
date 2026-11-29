-- Web UI sessions survive restarts (e.g. after an update from the UI).
CREATE TABLE IF NOT EXISTS sessions (
    id_hash    TEXT PRIMARY KEY,
    expires_at TIMESTAMP NOT NULL
);
