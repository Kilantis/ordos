CREATE TABLE ordos_resource_namespaces (
    name TEXT PRIMARY KEY,
    immutable INTEGER NOT NULL DEFAULT 0 CHECK (immutable IN (0, 1))
);

-- One row per catalogued object. 'chunked' names an object whose bytes are an
-- ordered sequence of content-addressed chunks; its blob is the manifest.
CREATE TABLE ordos_resource_objects (
    namespace TEXT NOT NULL REFERENCES ordos_resource_namespaces(name),
    key TEXT NOT NULL,
    etag TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('file', 'symlink', 'chunked')),
    size INTEGER NOT NULL CHECK (size >= 0),
    mode INTEGER NOT NULL,
    target TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    blob TEXT NOT NULL,
    PRIMARY KEY (namespace, key)
);

-- The labels an operator or a job attaches to an object, one row per name, so
-- a listing can filter and order on them in SQL. They belong to the key, not
-- to the bytes: replacing an object's content leaves them in place, a rename
-- carries them to the new key, and deleting the key removes them, which is
-- what the cascading foreign key expresses. A table rebuild of
-- ordos_resource_objects must therefore rebuild or re-point this child table.
CREATE TABLE ordos_resource_object_metas (
    namespace TEXT NOT NULL,
    key TEXT NOT NULL,
    name TEXT NOT NULL,
    value TEXT NOT NULL,
    PRIMARY KEY (namespace, key, name),
    FOREIGN KEY (namespace, key) REFERENCES ordos_resource_objects(namespace, key) ON UPDATE CASCADE ON DELETE CASCADE
);

-- Each row names one chunk, in order, of the object whose blob is manifest:
-- manifest is a blob key exactly as ordos_resource_objects.blob holds for a
-- 'chunked'-kind row (indeed the same value, once that row is published),
-- and chunk is the chunk's own blob key, published the same way any
-- whole-object blob is. Cumulative ordinal order gives each chunk's byte
-- offset within the object without storing it redundantly. This table lets
-- CollectUnused decide whether a chunk blob is still referenced with a plain
-- SQL join against whichever rows already protect a manifest, instead of
-- opening and parsing manifest blob content during a sweep (see cleanup.go).
CREATE TABLE ordos_resource_chunks (
    manifest TEXT NOT NULL,
    ordinal INTEGER NOT NULL,
    chunk TEXT NOT NULL,
    length INTEGER NOT NULL,
    PRIMARY KEY (manifest, ordinal)
);

CREATE TABLE ordos_resource_leases (
    id TEXT PRIMARY KEY,
    expires INTEGER NOT NULL
);

CREATE TABLE ordos_resource_pins (
    lease_id TEXT NOT NULL REFERENCES ordos_resource_leases(id) ON DELETE CASCADE,
    key TEXT NOT NULL,
    PRIMARY KEY (lease_id, key)
);

CREATE TABLE ordos_resource_deletions (
    blob TEXT PRIMARY KEY
);

CREATE TABLE ordos_resource_cleanup (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    source INTEGER NOT NULL,
    after_key TEXT NOT NULL
);

CREATE INDEX ordos_resource_objects_by_blob ON ordos_resource_objects(blob);
-- Ordering a namespace's listing by size: (size, key) is the ordering the
-- listing walks, key breaking the ties size leaves.
CREATE INDEX ordos_resource_objects_by_size ON ordos_resource_objects(namespace, size, key);
-- Searching a collection by label: (name, value) serves an exact value and a
-- value prefix. A substring of a value is not an index range and is not a
-- search this catalogue offers.
CREATE INDEX ordos_resource_object_metas_by_value ON ordos_resource_object_metas(namespace, name, value);
CREATE INDEX ordos_resource_chunks_by_chunk ON ordos_resource_chunks(chunk);
CREATE INDEX ordos_resource_pins_by_key ON ordos_resource_pins(key, lease_id);
CREATE INDEX ordos_resource_leases_by_expiry ON ordos_resource_leases(expires);
INSERT INTO ordos_resource_cleanup(id, source, after_key) VALUES (1, 0, '');
