-- Entry changes an entries trigger definition must receive, written with the
-- change and removed once received. id identifies the change for the
-- definition, so a repeated delivery admits each run once. body describes
-- the change; fired holds, by trigger name, the input of each trigger whose
-- condition the change meets. A delivery failing for a transient reason is
-- attempted again from next_attempt_at.
CREATE TABLE {{prefix}}element_trigger_calls (
    sequence INTEGER PRIMARY KEY,
    id TEXT NOT NULL UNIQUE,
    type TEXT NOT NULL,
    element_id TEXT NOT NULL,
    endpoint TEXT NOT NULL,
    body TEXT NOT NULL,
    fired TEXT NOT NULL,
    at TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TEXT NOT NULL DEFAULT ''
);

-- Runs still to start from the former per-workflow events are not carried
-- over: each definition now receives one call per change.
DROP TABLE {{prefix}}element_trigger_events;
