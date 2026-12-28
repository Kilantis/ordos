-- Each publication records the definitions it leaves published as a new
-- version. Versions are never updated or deleted.
CREATE TABLE {{prefix}}definitions_versions (
    number INTEGER PRIMARY KEY NOT NULL,
    published_at TEXT NOT NULL,
    experiments TEXT NOT NULL DEFAULT '{}' CHECK (json_type(experiments) = 'object'),
    author TEXT NOT NULL,
    metadata TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE {{prefix}}definitions_version_workflows (
    version INTEGER NOT NULL REFERENCES {{prefix}}definitions_versions(number),
    workflow_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    spec TEXT NOT NULL,
    PRIMARY KEY (version, workflow_id)
);

CREATE TABLE {{prefix}}definitions_version_triggers (
    version INTEGER NOT NULL REFERENCES {{prefix}}definitions_versions(number),
    trigger_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    definition TEXT NOT NULL,
    PRIMARY KEY (version, trigger_id)
);

-- Definitions published before versions existed become version 1, written by
-- the migration at upgrade time. The server's reserved workflows are not
-- published definitions. Without published definitions, the first publication
-- records version 1.
INSERT INTO {{prefix}}definitions_versions (number, published_at, author)
SELECT 1, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), 'migration'
WHERE EXISTS (SELECT 1 FROM {{prefix}}workflows WHERE reserved = 0)
   OR EXISTS (SELECT 1 FROM {{prefix}}hook_endpoints);

INSERT INTO {{prefix}}definitions_version_workflows (version, workflow_id, revision, spec)
SELECT 1, id, revision, spec FROM {{prefix}}workflows WHERE reserved = 0;

INSERT INTO {{prefix}}definitions_version_triggers (version, trigger_id, revision, definition)
SELECT 1, id, revision, definition FROM {{prefix}}hook_endpoints;
