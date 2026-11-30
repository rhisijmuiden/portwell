-- Phase 4: outgoing mail log, backup jobs and backup/restore runs.
CREATE TABLE IF NOT EXISTS mail_log (
    id         TEXT PRIMARY KEY,
    recipients TEXT NOT NULL,
    subject    TEXT NOT NULL,
    template   TEXT NOT NULL,
    ok         BOOLEAN NOT NULL,
    error      TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS mail_log_created ON mail_log(created_at);

CREATE TABLE IF NOT EXISTS backup_jobs (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    config      TEXT NOT NULL,             -- JSON, secrets sealed
    last_run_at TIMESTAMP,
    next_run_at TIMESTAMP,
    created_at  TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at  TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS backup_runs (
    id          TEXT PRIMARY KEY,
    job_id      TEXT NOT NULL DEFAULT '',  -- empty for a restore from an ad-hoc target
    job_name    TEXT NOT NULL DEFAULT '',
    kind        TEXT NOT NULL,             -- full | incremental | restore
    status      TEXT NOT NULL,             -- running | ok | failed
    set_id      TEXT NOT NULL DEFAULT '',  -- backup set on the remote target
    files       INTEGER NOT NULL DEFAULT 0,
    bytes       BIGINT NOT NULL DEFAULT 0,
    error       TEXT NOT NULL DEFAULT '',
    log         TEXT NOT NULL DEFAULT '',
    started_at  TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    finished_at TIMESTAMP
);
CREATE INDEX IF NOT EXISTS backup_runs_started ON backup_runs(started_at);
