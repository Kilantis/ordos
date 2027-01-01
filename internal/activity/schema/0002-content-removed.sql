-- Keep the call after its unretained content expires.
ALTER TABLE ordos_activity ADD COLUMN content_removed INTEGER NOT NULL DEFAULT 0;
