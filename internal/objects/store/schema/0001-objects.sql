CREATE TABLE ordos_resource_namespaces (
    name TEXT PRIMARY KEY,
    immutable INTEGER NOT NULL DEFAULT 0 CHECK (immutable IN (0, 1))
);

-- One row per stored object. A chunked object's bytes are an ordered sequence
-- of content-addressed chunks, and its blob is their manifest. A hidden row has
-- no bytes: in an element's layer, it hides the global file at the same key.
-- base is the ETag of the global file a layer's row started from, empty when
-- there was none.
CREATE TABLE ordos_resource_objects (
    namespace TEXT NOT NULL REFERENCES ordos_resource_namespaces(name) ON DELETE CASCADE,
    key TEXT NOT NULL,
    id TEXT NOT NULL UNIQUE,
    revision INTEGER NOT NULL,
    etag TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('file', 'symlink', 'chunked', 'hidden')),
    size INTEGER NOT NULL CHECK (size >= 0),
    mode INTEGER NOT NULL,
    target TEXT NOT NULL,
    blob TEXT NOT NULL,
    base TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (namespace, key)
);
CREATE INDEX ordos_resource_objects_by_blob ON ordos_resource_objects(blob);
CREATE INDEX ordos_resource_objects_by_size ON ordos_resource_objects(namespace, size, key);
CREATE INDEX ordos_resource_objects_by_update ON ordos_resource_objects(namespace, updated_at, key);

-- Labels belong to the key: replacing the content keeps them, a rename moves
-- them and a deletion removes them.
CREATE TABLE ordos_resource_labels (
    namespace TEXT NOT NULL,
    key TEXT NOT NULL,
    name TEXT NOT NULL,
    value TEXT NOT NULL,
    PRIMARY KEY (namespace, key, name),
    FOREIGN KEY (namespace, key) REFERENCES ordos_resource_objects(namespace, key) ON UPDATE CASCADE ON DELETE CASCADE
);
CREATE INDEX ordos_resource_labels_by_value ON ordos_resource_labels(namespace, name, value);

-- The revisions the calls of a run cite: object is the row with its labels, as
-- JSON, and blob where its bytes are.
CREATE TABLE ordos_resource_revisions (
    id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    object TEXT NOT NULL,
    blob TEXT NOT NULL,
    PRIMARY KEY (id, revision)
);
CREATE INDEX ordos_resource_revisions_by_blob ON ordos_resource_revisions(blob);

-- The chunks of a manifest, in order. Cleanup finds here whether a chunk still
-- belongs to a manifest in use, without opening any.
CREATE TABLE ordos_resource_chunks (
    manifest TEXT NOT NULL,
    ordinal INTEGER NOT NULL,
    chunk TEXT NOT NULL,
    length INTEGER NOT NULL,
    PRIMARY KEY (manifest, ordinal)
);
CREATE INDEX ordos_resource_chunks_by_chunk ON ordos_resource_chunks(chunk);

-- A lease protects the bytes of a transfer in progress.
CREATE TABLE ordos_resource_leases (
    id TEXT PRIMARY KEY,
    expires INTEGER NOT NULL
);
CREATE INDEX ordos_resource_leases_by_expiry ON ordos_resource_leases(expires);
CREATE TABLE ordos_resource_pins (
    lease_id TEXT NOT NULL REFERENCES ordos_resource_leases(id) ON DELETE CASCADE,
    key TEXT NOT NULL,
    PRIMARY KEY (lease_id, key)
);
CREATE INDEX ordos_resource_pins_by_key ON ordos_resource_pins(key, lease_id);

-- Blobs a cleanup has started to delete, and where the next cleanup resumes.
CREATE TABLE ordos_resource_deletions (
    blob TEXT PRIMARY KEY
);
CREATE TABLE ordos_resource_cleanup (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    source INTEGER NOT NULL,
    after_key TEXT NOT NULL
);
INSERT INTO ordos_resource_cleanup(id, source, after_key) VALUES (1, 0, '');
