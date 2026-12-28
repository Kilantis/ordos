-- One record per element, created with its first run. The current status,
-- its author (a JSON author) and note repeat the latest status change.
CREATE TABLE {{prefix}}elements (
    type TEXT NOT NULL,
    id TEXT NOT NULL,
    title TEXT NOT NULL DEFAULT '',
    link TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('open', 'closed')),
    status_changed_at TEXT NOT NULL,
    status_author TEXT NOT NULL,
    status_note TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    PRIMARY KEY (type, id)
);

-- The first run draws its arms before opening the element in the same transaction.
CREATE TABLE {{prefix}}element_arms (
    type TEXT NOT NULL,
    id TEXT NOT NULL,
    experiment TEXT NOT NULL,
    arm TEXT NOT NULL,
    PRIMARY KEY (type, id, experiment),
    FOREIGN KEY (type, id) REFERENCES {{prefix}}elements(type, id) DEFERRABLE INITIALLY DEFERRED
);

-- Status changes, in insertion order.
CREATE TABLE {{prefix}}element_statuses (
    type TEXT NOT NULL,
    id TEXT NOT NULL,
    at TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('open', 'closed')),
    author TEXT NOT NULL,
    note TEXT NOT NULL DEFAULT ''
);

CREATE INDEX {{prefix}}element_statuses_of_one_element ON {{prefix}}element_statuses (type, id);

-- Entries of an element. Empty text stands for an absent optional field.
CREATE TABLE {{prefix}}element_entries (
    type TEXT NOT NULL,
    id TEXT NOT NULL,
    key TEXT NOT NULL,
    title TEXT NOT NULL,
    section TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT '' CHECK (state IN ('', 'open', 'done', 'failed', 'cancelled')),
    who TEXT NOT NULL DEFAULT '' CHECK (who IN ('', 'person', 'ordos')),
    link TEXT NOT NULL DEFAULT '',
    detail TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL,
    PRIMARY KEY (type, id, key)
);

-- Changes of entries, in insertion order, kept after an entry's deletion.
-- changes holds the changed fields as {field: [previous, new]}.
CREATE TABLE {{prefix}}element_entry_changes (
    sequence INTEGER PRIMARY KEY,
    type TEXT NOT NULL,
    id TEXT NOT NULL,
    key TEXT NOT NULL,
    at TEXT NOT NULL,
    author TEXT NOT NULL,
    action TEXT NOT NULL,
    changes TEXT NOT NULL,
    comment TEXT NOT NULL DEFAULT ''
);

CREATE INDEX {{prefix}}element_entry_changes_of_one_entry ON {{prefix}}element_entry_changes (type, id, key);

-- Runs an entries trigger must start, written with the entry change that
-- fired it and removed once the run exists. id identifies the change and
-- the subscribing workflow, so a repeated delivery admits one run.
CREATE TABLE {{prefix}}element_trigger_events (
    sequence INTEGER PRIMARY KEY,
    id TEXT NOT NULL UNIQUE,
    type TEXT NOT NULL,
    element_id TEXT NOT NULL,
    endpoint TEXT NOT NULL,
    trigger TEXT NOT NULL,
    workflow TEXT NOT NULL,
    step TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL,
    at TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    fault TEXT NOT NULL DEFAULT ''
);

-- Existing elements receive a record: open with a queued, running or paused
-- run, closed otherwise, closed when their last run ended. Runs of the
-- server's own reserved workflows have no element record. INSERT OR IGNORE
-- keeps records that already exist.
INSERT OR IGNORE INTO {{prefix}}elements (type, id, status, status_changed_at, status_author, status_note, created_at)
SELECT r.element_type, r.element_id,
    CASE WHEN max(r.state IN ('queued', 'running', 'paused')) = 1 THEN 'open' ELSE 'closed' END,
    CASE WHEN max(r.state IN ('queued', 'running', 'paused')) = 1 THEN min(r.created_at)
        ELSE max(coalesce(r.ended_at, r.created_at)) END,
    '{"kind":"ordos"}',
    'Set by the element records migration',
    min(r.created_at)
FROM {{prefix}}workflow_runs r
WHERE r.workflow NOT IN (SELECT w.id FROM {{prefix}}workflows w WHERE w.reserved = 1)
GROUP BY r.element_type, r.element_id;

INSERT INTO {{prefix}}element_statuses (type, id, at, status, author, note)
SELECT e.type, e.id, e.status_changed_at, e.status, e.status_author, e.status_note
FROM {{prefix}}elements e
WHERE NOT EXISTS (SELECT 1 FROM {{prefix}}element_statuses s WHERE s.type = e.type AND s.id = e.id);
