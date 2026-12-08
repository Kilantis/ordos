-- Find the versions that recorded one revision of a definition, to identify
-- the version that last created or changed it.
CREATE INDEX {{prefix}}definitions_version_workflows_history
    ON {{prefix}}definitions_version_workflows (workflow_id, revision, version);
CREATE INDEX {{prefix}}definitions_version_triggers_history
    ON {{prefix}}definitions_version_triggers (trigger_id, revision, version);
