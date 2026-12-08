-- A run's object journal: one row per operation a job performed, carrying the
-- address it touched, the content hash and object metadata it observed, and,
-- for a write or a deletion, the ones it replaced, so a run's diff reports
-- what the job saw rather than what the catalogue holds now.
CREATE TABLE ordos_resource_operations (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id TEXT NOT NULL,
    job_run_id TEXT NOT NULL,
    operation TEXT NOT NULL,
    namespace TEXT NOT NULL,
    key TEXT NOT NULL,
    -- The key a rename moved the object away from; empty for every other
    -- operation, which addresses one key without moving it.
    before_key TEXT NOT NULL DEFAULT '',
    etag TEXT NOT NULL,
    before_etag TEXT NOT NULL,
    at TEXT NOT NULL,
    -- object and before_object hold the observed objects.Object as JSON,
    -- blob and before_blob the blob key its bytes live at.
    object TEXT NOT NULL DEFAULT '',
    blob TEXT NOT NULL DEFAULT '',
    before_blob TEXT NOT NULL DEFAULT '',
    before_object TEXT NOT NULL DEFAULT ''
);
CREATE INDEX ordos_resource_operations_run ON ordos_resource_operations(run_id, id);
CREATE INDEX ordos_resource_operations_job ON ordos_resource_operations(run_id, job_run_id, id);
CREATE INDEX ordos_resource_operations_blob ON ordos_resource_operations(blob);
CREATE INDEX ordos_resource_operations_before_blob ON ordos_resource_operations(before_blob);
