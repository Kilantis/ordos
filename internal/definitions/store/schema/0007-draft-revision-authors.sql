-- Each draft revision records the identity that wrote it and the time, in
-- RFC 3339 UTC. Revisions written before this migration have neither.
ALTER TABLE {{prefix}}definitions_draft_revisions ADD COLUMN author TEXT;
ALTER TABLE {{prefix}}definitions_draft_revisions ADD COLUMN saved_at TEXT;
