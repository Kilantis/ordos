CREATE TABLE {{prefix}}workflows (
    id TEXT PRIMARY KEY,
    spec TEXT NOT NULL,
    paused INTEGER NOT NULL DEFAULT 0,
    revision INTEGER NOT NULL DEFAULT 1,
    reserved INTEGER NOT NULL DEFAULT 0
);

-- effective_arrival = created_at - priority * priority_interval, fixed at creation.
CREATE TABLE {{prefix}}workflow_runs (
    id TEXT PRIMARY KEY,
    workflow TEXT NOT NULL,
    start_step TEXT NOT NULL,
    element_type TEXT NOT NULL,
    element_id TEXT NOT NULL,
    events TEXT NOT NULL,
    priority INTEGER NOT NULL,
    state TEXT NOT NULL,
    step TEXT NOT NULL,
    step_since TEXT,
    result TEXT NOT NULL,
    created_at TEXT NOT NULL,
    started_at TEXT,
    ended_at TEXT,
    followed TEXT NOT NULL,
    passes TEXT NOT NULL,
    lock TEXT,
    effective_arrival TEXT NOT NULL,
    step_entry INTEGER NOT NULL DEFAULT 0,
    handover_run TEXT,
    handover_step TEXT,
    handover_step_entry INTEGER,
    workflow_revision INTEGER NOT NULL DEFAULT 1,
    workflow_spec TEXT NOT NULL DEFAULT '{}',
    group_name TEXT NOT NULL DEFAULT '',
    pending_end TEXT,
    arms TEXT NOT NULL DEFAULT '{}' CHECK (json_type(arms) = 'object'),
    trial TEXT CHECK ((trial IS NOT NULL) = (element_type = 'trial')
        AND (trial IS NULL OR (element_id = id AND json_valid(trial))))
);

CREATE TABLE {{prefix}}job_runs (
    id TEXT PRIMARY KEY,
    run TEXT NOT NULL,
    workflow TEXT NOT NULL,
    step TEXT NOT NULL,
    job TEXT NOT NULL,
    attempt INTEGER NOT NULL,
    element_type TEXT NOT NULL,
    element_id TEXT NOT NULL,
    events TEXT NOT NULL,
    spec TEXT NOT NULL,
    state TEXT NOT NULL,
    state_since TEXT NOT NULL,
    start_not_before TEXT NOT NULL,
    started_at TEXT,
    ended_at TEXT,
    slot INTEGER,
    result TEXT NOT NULL,
    step_entry INTEGER NOT NULL DEFAULT 0
);

-- History pages use rowid insertion order.
CREATE TABLE {{prefix}}run_history (
    run TEXT NOT NULL,
    at TEXT NOT NULL,
    kind TEXT NOT NULL,
    step TEXT NOT NULL,
    job_run TEXT NOT NULL,
    detail TEXT NOT NULL,
    -- Zero means the event does not concern a step visit or its entry is unknown.
    step_entry INTEGER NOT NULL DEFAULT 0
);

-- Admission and run creation commit together; there is no pending reservation.
CREATE TABLE {{prefix}}run_admissions (
    key TEXT PRIMARY KEY,
    fingerprint TEXT NOT NULL,
    run TEXT NOT NULL REFERENCES {{prefix}}workflow_runs(id)
);

CREATE TABLE {{prefix}}run_timing (
    run TEXT PRIMARY KEY REFERENCES {{prefix}}workflow_runs(id) ON DELETE CASCADE,
    value TEXT NOT NULL
);

CREATE TABLE {{prefix}}execution_config (
    kind TEXT NOT NULL CHECK (kind IN ('run','job')),
    id TEXT NOT NULL,
    value TEXT NOT NULL,
    PRIMARY KEY (kind,id)
);

-- Persists engine settings, including ordos pause flag.
CREATE TABLE {{prefix}}engine_state (
    name TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE INDEX {{prefix}}active_runs_by_group ON {{prefix}}workflow_runs(group_name)
WHERE started_at IS NOT NULL AND state IN ('running', 'paused');

CREATE INDEX {{prefix}}active_runs_by_workflow ON {{prefix}}workflow_runs(workflow)
WHERE started_at IS NOT NULL AND state IN ('running', 'paused');

CREATE INDEX {{prefix}}job_runs_of_one_run ON {{prefix}}job_runs (run);

CREATE INDEX {{prefix}}job_runs_of_one_state ON {{prefix}}job_runs (state);

-- A live attempt owns its slot until it reaches a terminal state.
CREATE UNIQUE INDEX {{prefix}}one_job_per_slot ON {{prefix}}job_runs (slot)
	WHERE state IN ('creating', 'starting', 'running', 'interrupting');

-- Concurrent scheduler rounds cannot create the same attempt twice.
CREATE UNIQUE INDEX {{prefix}}one_row_per_attempt ON {{prefix}}job_runs (run, step, step_entry, job, attempt);

-- A source step visit creates at most one successor, including after restart.
CREATE UNIQUE INDEX {{prefix}}one_run_per_handover
	ON {{prefix}}workflow_runs (handover_run, handover_step, handover_step_entry)
	WHERE handover_run IS NOT NULL;

-- Running and paused runs retain the group/element lock.
CREATE UNIQUE INDEX {{prefix}}one_run_per_lock ON {{prefix}}workflow_runs (lock)
	WHERE state IN ('running', 'paused');

CREATE INDEX {{prefix}}run_history_of_one_run ON {{prefix}}run_history (run);

CREATE INDEX {{prefix}}workflow_runs_by_effective_arrival ON {{prefix}}workflow_runs (effective_arrival)
	WHERE state = 'queued';

CREATE INDEX {{prefix}}workflow_runs_of_one_element ON {{prefix}}workflow_runs (element_type, element_id, state);

CREATE INDEX {{prefix}}workflow_runs_of_one_workflow ON {{prefix}}workflow_runs (workflow, state);
