CREATE TABLE {{prefix}}schedule_occurrences (
    id INTEGER PRIMARY KEY,
    endpoint TEXT NOT NULL,
    trigger_name TEXT NOT NULL,
    scheduled_at INTEGER NOT NULL,
    timezone TEXT NOT NULL,
    element_type TEXT NOT NULL,
    element_id TEXT NOT NULL,
    UNIQUE (endpoint, trigger_name, scheduled_at)
);

CREATE TABLE {{prefix}}schedule_deliveries (
    occurrence INTEGER NOT NULL REFERENCES {{prefix}}schedule_occurrences(id),
    workflow TEXT NOT NULL,
    start_step TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at INTEGER NOT NULL,
    run_id TEXT,
    refusal TEXT,
    PRIMARY KEY (occurrence, workflow),
    CHECK (run_id IS NULL OR refusal IS NULL)
);

CREATE INDEX {{prefix}}schedule_deliveries_pending
    ON {{prefix}}schedule_deliveries (next_attempt_at, occurrence, workflow)
    WHERE run_id IS NULL AND refusal IS NULL;
