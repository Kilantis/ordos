-- A version records the prompts of its project and the project context,
-- common to all its workflows, as a JSON object.
ALTER TABLE {{prefix}}definitions_versions ADD COLUMN prompts TEXT NOT NULL DEFAULT '{}';
