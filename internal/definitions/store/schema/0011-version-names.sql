-- A version keeps the short name given at publication; empty when none was given.
ALTER TABLE {{prefix}}definitions_versions ADD COLUMN name TEXT NOT NULL DEFAULT '';
