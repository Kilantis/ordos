CREATE TABLE ordos_corpus_entries (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    id TEXT NOT NULL UNIQUE,
    collection TEXT NOT NULL CHECK (collection IN ('memory', 'knowledge')),
    -- The element whose layer holds the entry, as type/id; empty when global.
    element TEXT NOT NULL CHECK (element = '' OR collection = 'memory'),
    key TEXT NOT NULL,
    revision INTEGER NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('active', 'excluded', 'hidden', 'deleted')),
    -- In a layer, the revision of the global entry this one started from, or
    -- zero when there was none.
    base INTEGER NOT NULL,
    summary TEXT NOT NULL,
    media_type TEXT NOT NULL,
    language TEXT NOT NULL,
    source_name TEXT NOT NULL,
    source_id TEXT NOT NULL,
    source_url TEXT NOT NULL,
    source_version TEXT NOT NULL,
    refs TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL,
    -- Last, so reading the other columns skips the text.
    text TEXT NOT NULL,
    UNIQUE (collection, element, key)
);
CREATE INDEX ordos_corpus_entries_updated ON ordos_corpus_entries(collection, element, updated_at, id);
CREATE UNIQUE INDEX ordos_corpus_entries_source ON ordos_corpus_entries(source_name, source_id)
    WHERE collection = 'knowledge' AND state <> 'deleted';

-- Every change of an entry. entry_state holds the entry as the change left it,
-- as JSON without its text. text is kept once a later change replaces it, for
-- as long as a recorded call cites the revision; the current text is only in
-- ordos_corpus_entries. A write a job was not granted has a row here and none
-- there.
CREATE TABLE ordos_corpus_revisions (
    entry TEXT NOT NULL,
    revision INTEGER NOT NULL,
    action TEXT NOT NULL,
    actor TEXT NOT NULL,
    at TEXT NOT NULL,
    entry_state TEXT NOT NULL,
    text TEXT,
    PRIMARY KEY (entry, revision)
) WITHOUT ROWID;
CREATE INDEX ordos_corpus_revisions_kept ON ordos_corpus_revisions(at) WHERE text IS NOT NULL;

CREATE VIRTUAL TABLE ordos_corpus_search USING fts5(
    summary, text, content='ordos_corpus_entries', content_rowid='seq', tokenize='unicode61'
);
CREATE TRIGGER ordos_corpus_entries_insert AFTER INSERT ON ordos_corpus_entries WHEN new.state = 'active' BEGIN
    INSERT INTO ordos_corpus_search(rowid, summary, text) VALUES (new.seq, new.summary, new.text);
END;
CREATE TRIGGER ordos_corpus_entries_update AFTER UPDATE ON ordos_corpus_entries BEGIN
    INSERT INTO ordos_corpus_search(ordos_corpus_search, rowid, summary, text)
        SELECT 'delete', old.seq, old.summary, old.text WHERE old.state = 'active';
    INSERT INTO ordos_corpus_search(rowid, summary, text)
        SELECT new.seq, new.summary, new.text WHERE new.state = 'active';
END;
CREATE TRIGGER ordos_corpus_entries_delete AFTER DELETE ON ordos_corpus_entries WHEN old.state = 'active' BEGIN
    INSERT INTO ordos_corpus_search(ordos_corpus_search, rowid, summary, text) VALUES ('delete', old.seq, old.summary, old.text);
END;

-- The embeddings (internal/corpus/index). An entry's passages describe its
-- current text; targets queues the entries to embed.
CREATE TABLE ordos_corpus_index (
    fingerprint TEXT NOT NULL,
    rebuilding INTEGER NOT NULL,
    request TEXT NOT NULL
);
INSERT INTO ordos_corpus_index VALUES ('', 1, '');

CREATE TABLE ordos_corpus_targets (
    entry TEXT PRIMARY KEY,
    input_hash TEXT NOT NULL,
    -- A new attempt invalidates outstanding results even for identical text.
    attempt_id BLOB NOT NULL DEFAULT (randomblob(16)),
    state TEXT NOT NULL DEFAULT 'pending',
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt INTEGER NOT NULL DEFAULT 0,
    error TEXT NOT NULL DEFAULT '',
    request TEXT NOT NULL DEFAULT ''
);
CREATE INDEX ordos_corpus_targets_due ON ordos_corpus_targets(state, next_attempt);

CREATE TABLE ordos_corpus_passages (
    id INTEGER PRIMARY KEY,
    entry TEXT NOT NULL,
    start INTEGER NOT NULL,
    end INTEGER NOT NULL,
    section TEXT NOT NULL,
    embedding BLOB NOT NULL
);
CREATE INDEX ordos_corpus_passages_entry ON ordos_corpus_passages(entry);
