-- Audit alerts and statistics.

-- Alert rules: mail selected people when matching activity happens, for
-- example when files in a folder change. The rule settings are JSON so new
-- filters do not need a migration.
CREATE TABLE IF NOT EXISTS alert_rules (
    id            TEXT PRIMARY KEY,
    name          TEXT NOT NULL,
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    config        TEXT NOT NULL DEFAULT '{}',
    last_fired_at TIMESTAMP,
    fired_count   BIGINT NOT NULL DEFAULT 0,
    created_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Traffic per hour and protocol, written by the statistics collector.
CREATE TABLE IF NOT EXISTS traffic_stats (
    bucket     TIMESTAMP NOT NULL,
    protocol   TEXT NOT NULL,
    bytes_in   BIGINT NOT NULL DEFAULT 0,
    bytes_out  BIGINT NOT NULL DEFAULT 0,
    peak_conns INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (bucket, protocol)
);

CREATE INDEX IF NOT EXISTS audit_log_user_at ON audit_log(username, at);
CREATE INDEX IF NOT EXISTS audit_log_action_at ON audit_log(action, at);
