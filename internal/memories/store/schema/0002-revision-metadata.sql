ALTER TABLE {{prefix}}revisions ADD COLUMN metadata TEXT NOT NULL DEFAULT '';
CREATE INDEX {{prefix}}activity_version ON {{prefix}}activity(run_id,memory,revision,before_revision);
