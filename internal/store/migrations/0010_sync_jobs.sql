-- Synchronisation jobs between two folders on different systems.
CREATE TABLE IF NOT EXISTS sync_jobs (
    id          TEXT PRIMARY KEY,
    -- '' = job of the server. No foreign key: jobs of a deleted user are put
    -- on hold, so an administrator can take them over.
    owner_id    TEXT NOT NULL DEFAULT '',
    owner_name  TEXT NOT NULL DEFAULT '',
    held        BOOLEAN NOT NULL DEFAULT FALSE,
    name        TEXT NOT NULL,
    enabled     BOOLEAN NOT NULL DEFAULT FALSE,
    config      TEXT NOT NULL,              -- JSON, secrets sealed
    state_key   TEXT NOT NULL DEFAULT '',   -- which locations sync_state belongs to
    failures    INTEGER NOT NULL DEFAULT 0, -- failed runs in a row
    last_run_at TIMESTAMP,
    next_run_at TIMESTAMP,
    created_at  TIMESTAMP NOT NULL,
    updated_at  TIMESTAMP NOT NULL
);
CREATE INDEX IF NOT EXISTS sync_jobs_owner ON sync_jobs(owner_id);

CREATE TABLE IF NOT EXISTS sync_runs (
    id          TEXT PRIMARY KEY,
    job_id      TEXT NOT NULL,
    owner_id    TEXT NOT NULL DEFAULT '',
    job_name    TEXT NOT NULL DEFAULT '',
    kind        TEXT NOT NULL,             -- run | preview
    origin      TEXT NOT NULL,             -- manual | schedule | retry
    username    TEXT NOT NULL DEFAULT '',  -- who started it by hand
    status      TEXT NOT NULL,             -- running | ok | partial | blocked | failed | cancelled
    summary     TEXT NOT NULL DEFAULT '{}',
    changes     INTEGER NOT NULL DEFAULT 0,
    bytes       BIGINT NOT NULL DEFAULT 0,
    error       TEXT NOT NULL DEFAULT '',
    started_at  TIMESTAMP NOT NULL,
    finished_at TIMESTAMP
);
CREATE INDEX IF NOT EXISTS sync_runs_job ON sync_runs(job_id, started_at);
CREATE INDEX IF NOT EXISTS sync_runs_started ON sync_runs(started_at);

-- Audit log: what each run did with every file.
CREATE TABLE IF NOT EXISTS sync_items (
    run_id TEXT NOT NULL REFERENCES sync_runs(id) ON DELETE CASCADE,
    seq    INTEGER NOT NULL,
    at     TIMESTAMP NOT NULL,
    action TEXT NOT NULL,               -- copy | delete | mkdir | rmdir | keep_both | conflict | skip | compare
    side   TEXT NOT NULL DEFAULT '',    -- the side that changed: a | b
    path   TEXT NOT NULL,
    size   BIGINT NOT NULL DEFAULT 0,
    ok     BOOLEAN NOT NULL,
    reason TEXT NOT NULL DEFAULT '',    -- code, translated in the web UI
    detail TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (run_id, seq)
);

-- What both sides looked like after the last successful sync. This is how a
-- deleted file is told apart from a new one.
CREATE TABLE IF NOT EXISTS sync_state (
    job_id   TEXT NOT NULL REFERENCES sync_jobs(id) ON DELETE CASCADE,
    item_key TEXT NOT NULL,
    data     TEXT NOT NULL,
    PRIMARY KEY (job_id, item_key)
);

CREATE TABLE IF NOT EXISTS sync_conflicts (
    job_id     TEXT NOT NULL REFERENCES sync_jobs(id) ON DELETE CASCADE,
    item_key   TEXT NOT NULL,
    data       TEXT NOT NULL,              -- both versions, JSON
    resolution TEXT NOT NULL DEFAULT '',   -- a | b | both, applied by the next run
    found_at   TIMESTAMP NOT NULL,
    PRIMARY KEY (job_id, item_key)
);

-- Daily or weekly status mail per user.
CREATE TABLE IF NOT EXISTS sync_reports (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    config  TEXT NOT NULL,
    last_at TIMESTAMP,
    next_at TIMESTAMP
);
