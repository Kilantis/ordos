-- A version records the element declarations of its project, common to all
-- its workflows, as a JSON object of declarations by element type.
ALTER TABLE {{prefix}}definitions_versions ADD COLUMN elements TEXT NOT NULL DEFAULT '{}';
