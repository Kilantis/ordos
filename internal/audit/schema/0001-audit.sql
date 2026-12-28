-- One row per recorded request. objects is a JSON array of paths.
CREATE TABLE ordos_audit (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    at TEXT NOT NULL,
    class TEXT NOT NULL,
    principal TEXT NOT NULL,
    proof TEXT NOT NULL,
    operation TEXT NOT NULL,
    method TEXT NOT NULL,
    path TEXT NOT NULL,
    status INTEGER NOT NULL,
    run_id TEXT NOT NULL,
    job_run_id TEXT NOT NULL,
    objects TEXT NOT NULL CHECK (json_valid(objects))
);
CREATE INDEX ordos_audit_at ON ordos_audit(at);
CREATE INDEX ordos_audit_principal ON ordos_audit(principal, id);
CREATE INDEX ordos_audit_run ON ordos_audit(run_id, id);
