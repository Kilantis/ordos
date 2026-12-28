-- A version records the variables its definitions declare, common to all its
-- workflows, as a JSON object of plain or per-arm values by name.
ALTER TABLE {{prefix}}definitions_versions ADD COLUMN variables TEXT NOT NULL DEFAULT '{}';
