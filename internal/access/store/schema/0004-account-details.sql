ALTER TABLE {{prefix}}auth_identities ADD COLUMN name TEXT NOT NULL DEFAULT '';
ALTER TABLE {{prefix}}auth_identities ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1));
