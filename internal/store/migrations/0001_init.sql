-- Portwell schema v1: key/value settings. Later phases add users, groups,
-- storage backends, shares, mail templates and backup jobs.
CREATE TABLE IF NOT EXISTS settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
