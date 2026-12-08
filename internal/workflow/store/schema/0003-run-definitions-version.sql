-- The published definitions version current when the run was created. NULL
-- for the server's own runs and for runs created before versions existed.
ALTER TABLE {{prefix}}workflow_runs ADD COLUMN definitions_version INTEGER;
