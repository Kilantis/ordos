-- Disable legacy mappings and retain their grants for operator recovery.
UPDATE {{prefix}}auth_federations SET enabled = 0;

DROP INDEX {{prefix}}auth_federation_grants_unique;
ALTER TABLE {{prefix}}auth_federation_grants RENAME TO {{prefix}}auth_federation_grants_v1;

CREATE TABLE {{prefix}}auth_federation_grants (
    id TEXT PRIMARY KEY,
    federation_id TEXT NOT NULL REFERENCES {{prefix}}auth_federations(id) ON DELETE CASCADE,
    attribute TEXT NOT NULL,
    value TEXT NOT NULL,
    roles TEXT NOT NULL,
    created INTEGER NOT NULL,
    created_by TEXT NOT NULL
);

CREATE UNIQUE INDEX {{prefix}}auth_federation_grants_unique ON {{prefix}}auth_federation_grants(federation_id, attribute, value);
