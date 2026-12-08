CREATE INDEX {{prefix}}workflow_runs_created_order ON {{prefix}}workflow_runs(created_at,id);
CREATE INDEX {{prefix}}workflow_runs_workflow_order ON {{prefix}}workflow_runs(workflow,id);
CREATE INDEX {{prefix}}workflow_runs_state_order ON {{prefix}}workflow_runs(state,id);
