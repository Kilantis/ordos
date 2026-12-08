-- Several drafts can be edited at once. Each records an optional name and the
-- version it started from; a draft open at upgrade starts from the current
-- version.
DROP INDEX {{prefix}}one_definitions_draft;
ALTER TABLE {{prefix}}definitions_drafts ADD COLUMN name TEXT NOT NULL DEFAULT '';
ALTER TABLE {{prefix}}definitions_drafts ADD COLUMN base_version INTEGER NOT NULL DEFAULT 0;
UPDATE {{prefix}}definitions_drafts
SET base_version = (SELECT COALESCE(MAX(number), 0) FROM {{prefix}}definitions_versions);
