ALTER TABLE {{prefix}}auth_identities ADD COLUMN public_id TEXT NOT NULL DEFAULT '';
UPDATE {{prefix}}auth_identities SET public_id = lower(hex(randomblob(16))) WHERE kind = 'service';
CREATE UNIQUE INDEX {{prefix}}auth_service_public_id ON {{prefix}}auth_identities(public_id) WHERE kind = 'service';
