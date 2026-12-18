CREATE TABLE {{prefix}}schedule_state (
    endpoint TEXT NOT NULL,
    trigger_name TEXT NOT NULL,
    paused INTEGER NOT NULL CHECK (paused IN (0, 1)),
    changed_at INTEGER NOT NULL,
    PRIMARY KEY (endpoint, trigger_name)
);
