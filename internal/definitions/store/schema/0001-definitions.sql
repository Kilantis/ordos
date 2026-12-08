CREATE TABLE {{prefix}}definitions_drafts (
    id TEXT PRIMARY KEY NOT NULL,
    definitions TEXT NOT NULL
);

CREATE TABLE {{prefix}}hook_endpoints (
    id TEXT PRIMARY KEY NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1,
    definition TEXT NOT NULL
);

CREATE TABLE {{prefix}}hook_workflows (
    endpoint_id TEXT NOT NULL REFERENCES {{prefix}}hook_endpoints(id) ON DELETE CASCADE,
    workflow_id TEXT NOT NULL REFERENCES {{prefix}}workflows(id) ON DELETE RESTRICT,
    PRIMARY KEY (endpoint_id, workflow_id)
);

CREATE INDEX {{prefix}}hook_endpoints_by_path
    ON {{prefix}}hook_endpoints(json_extract(definition, '$.path'));

CREATE INDEX {{prefix}}hook_workflows_target ON {{prefix}}hook_workflows(workflow_id);

CREATE UNIQUE INDEX {{prefix}}one_definitions_draft ON {{prefix}}definitions_drafts ((1));
