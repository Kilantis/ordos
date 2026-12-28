-- Stable batch numbers make retries idempotent. Delete log rows only after archival.
CREATE TABLE {{prefix}}job_log (
    job_run TEXT NOT NULL,
    number INTEGER NOT NULL,
    records TEXT NOT NULL,
    bytes INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (job_run, number)
);

-- Progress outlives log rows. First contact is set once; NULL means no contact.
CREATE TABLE {{prefix}}job_progress (
    job_run TEXT PRIMARY KEY,
    first_contact_at TEXT,
    outcome TEXT,
    action TEXT,
    artifact_error TEXT NOT NULL DEFAULT '',
    log_closed INTEGER NOT NULL DEFAULT 0,
    log_archived INTEGER NOT NULL DEFAULT 0,
    -- Set once the lifecycle has deleted the archive.
    log_removed INTEGER NOT NULL DEFAULT 0,
    actions_closed INTEGER NOT NULL DEFAULT 0,
    run_id TEXT,
    last_batch INTEGER NOT NULL DEFAULT 0,
    next_record INTEGER NOT NULL DEFAULT 0,
    first_record INTEGER NOT NULL DEFAULT 0,
    usage_bytes INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE {{prefix}}job_refresh_tokens (
    token_hash BLOB PRIMARY KEY,
    job_run TEXT NOT NULL,
    expires_at TEXT NOT NULL
);

CREATE TABLE {{prefix}}job_usage (
    sequence INTEGER PRIMARY KEY,
    job_run TEXT NOT NULL,
    report_id TEXT NOT NULL,
    report TEXT NOT NULL,
    recorded_at TEXT,
    pricing TEXT,
    UNIQUE (job_run, report_id)
);

CREATE TABLE {{prefix}}model_prices (
    model TEXT PRIMARY KEY,
    tariff TEXT NOT NULL
);

CREATE TABLE {{prefix}}run_context (
    run_id TEXT PRIMARY KEY,
    languages TEXT NOT NULL
);

CREATE TABLE {{prefix}}run_log_policy (
    run_id TEXT PRIMARY KEY,
    max_bytes INTEGER NOT NULL CHECK (max_bytes > 0)
);

CREATE TABLE {{prefix}}worker_settings (
    job_run TEXT PRIMARY KEY,
    retry_delay INTEGER NOT NULL,
    cleanup_timeout INTEGER NOT NULL,
    log_flush_interval INTEGER NOT NULL DEFAULT 3000000000 CHECK (log_flush_interval > 0)
);

CREATE INDEX {{prefix}}job_refresh_tokens_run ON {{prefix}}job_refresh_tokens(job_run);

CREATE INDEX {{prefix}}job_usage_execution ON {{prefix}}job_usage(job_run, sequence);

CREATE INDEX {{prefix}}job_usage_time ON {{prefix}}job_usage(recorded_at, sequence);

CREATE INDEX {{prefix}}log_progress_by_run ON {{prefix}}job_progress(run_id);

-- A committed removal must survive a restart or an unavailable object store.
CREATE TABLE {{prefix}}log_deletions (
    job_run TEXT PRIMARY KEY
);
