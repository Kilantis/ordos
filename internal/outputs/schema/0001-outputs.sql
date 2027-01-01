-- One row per output a job added, in the order they were added. data is JSON,
-- or empty when the output has none. Its files are the objects of the namespace
-- output/<job_run>/<id>, closed when the row is written.
CREATE TABLE ordos_outputs (
    sequence INTEGER PRIMARY KEY AUTOINCREMENT,
    id TEXT NOT NULL UNIQUE,
    run TEXT NOT NULL,
    job_run TEXT NOT NULL,
    name TEXT NOT NULL,
    data TEXT NOT NULL,
    outcome TEXT NOT NULL CHECK (outcome IN ('retained', 'unretained')),
    -- Set once the lifecycle has dropped the data and the files.
    removed INTEGER NOT NULL DEFAULT 0,
    at TEXT NOT NULL
);
CREATE INDEX ordos_outputs_by_run ON ordos_outputs(run, sequence);
CREATE INDEX ordos_outputs_by_job_run ON ordos_outputs(job_run, sequence);
