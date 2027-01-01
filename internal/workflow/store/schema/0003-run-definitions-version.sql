-- The published definitions version current when the run was created. NULL
-- for trials and the server's own runs.
ALTER TABLE {{prefix}}workflow_runs ADD COLUMN definitions_version INTEGER;
