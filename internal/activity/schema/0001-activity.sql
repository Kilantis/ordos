-- The calls the jobs of a run made. item and revision name what a call read or
-- wrote, before_item and before_revision what a change replaced; the stores
-- keep those revisions as long as a row cites them.
CREATE TABLE ordos_activity (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id TEXT NOT NULL,
    job_run_id TEXT NOT NULL,
    api TEXT NOT NULL,
    resource TEXT NOT NULL,
    operation TEXT NOT NULL,
    outcome TEXT NOT NULL,
    element TEXT NOT NULL,
    key TEXT NOT NULL,
    query TEXT NOT NULL,
    item TEXT NOT NULL,
    revision INTEGER NOT NULL,
    before_item TEXT NOT NULL,
    before_revision INTEGER NOT NULL,
    at TEXT NOT NULL
);
CREATE INDEX ordos_activity_run ON ordos_activity(run_id, id);
CREATE INDEX ordos_activity_item ON ordos_activity(item, revision);
CREATE INDEX ordos_activity_before ON ordos_activity(before_item, before_revision);
