-- Memories are text an agent wrote for itself: they have no source, so this
-- table has no source columns and no source-identity index, unlike documents
-- (internal/documents/store).
CREATE TABLE {{prefix}}entries (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    id TEXT NOT NULL UNIQUE,
    scope TEXT NOT NULL,
    key TEXT NOT NULL,
    revision INTEGER NOT NULL,
    state TEXT NOT NULL,
    title TEXT NOT NULL,
    text TEXT NOT NULL,
    input_hash TEXT NOT NULL,
    media_type TEXT NOT NULL,
    language TEXT NOT NULL,
    refs TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL,
    UNIQUE(scope,key)
);
CREATE INDEX {{prefix}}updated_order ON {{prefix}}entries(updated_at,id);
CREATE INDEX {{prefix}}title_order ON {{prefix}}entries(title COLLATE NOCASE,id);

CREATE TABLE {{prefix}}mutations (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    memory TEXT NOT NULL,
    scope TEXT NOT NULL,
    key TEXT NOT NULL,
    revision INTEGER NOT NULL,
    action TEXT NOT NULL,
    actor TEXT NOT NULL,
    at TEXT NOT NULL
);
CREATE INDEX {{prefix}}history ON {{prefix}}mutations(memory,seq);

CREATE VIRTUAL TABLE {{prefix}}search USING fts5(
    title,text,content='{{prefix}}entries',content_rowid='seq',tokenize='unicode61'
);
CREATE TRIGGER {{prefix}}entries_insert AFTER INSERT ON {{prefix}}entries WHEN new.state='active' BEGIN
    INSERT INTO {{prefix}}search(rowid,title,text) VALUES(new.seq,new.title,new.text);
END;
CREATE TRIGGER {{prefix}}entries_update AFTER UPDATE ON {{prefix}}entries BEGIN
    INSERT INTO {{prefix}}search({{prefix}}search,rowid,title,text)
        SELECT 'delete',old.seq,old.title,old.text WHERE old.state='active';
    INSERT INTO {{prefix}}search(rowid,title,text)
        SELECT new.seq,new.title,new.text WHERE new.state='active';
END;
CREATE TRIGGER {{prefix}}entries_delete AFTER DELETE ON {{prefix}}entries WHEN old.state='active' BEGIN
    INSERT INTO {{prefix}}search({{prefix}}search,rowid,title,text) VALUES('delete',old.seq,old.title,old.text);
END;

CREATE TABLE {{prefix}}reads (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    attempt TEXT NOT NULL,
    run_id TEXT NOT NULL,
    memory TEXT NOT NULL,
    revision INTEGER NOT NULL,
    at TEXT NOT NULL,
    UNIQUE(attempt,memory,revision)
);
CREATE INDEX {{prefix}}reads_run ON {{prefix}}reads(run_id,seq);

CREATE TABLE {{prefix}}activity (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id TEXT NOT NULL,
    job_id TEXT NOT NULL,
    memory TEXT NOT NULL,
    revision INTEGER NOT NULL,
    before_revision INTEGER NOT NULL,
    scope TEXT NOT NULL,
    key TEXT NOT NULL,
    operation TEXT NOT NULL,
    at TEXT NOT NULL,
    UNIQUE(job_id,memory,revision,operation)
);
CREATE INDEX {{prefix}}activity_run ON {{prefix}}activity(run_id,seq);
CREATE INDEX {{prefix}}activity_job ON {{prefix}}activity(run_id,job_id,seq);

-- Retains a memory's pre-replace body, keyed by the revision that body was
-- live under. A row here is retained only while {{prefix}}reads still cites
-- its revision, or it is still current.
CREATE TABLE {{prefix}}revisions (
    memory TEXT NOT NULL,
    revision INTEGER NOT NULL,
    title TEXT NOT NULL,
    text TEXT NOT NULL,
    PRIMARY KEY (memory, revision)
);

CREATE TABLE {{prefix}}index (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    epoch TEXT NOT NULL DEFAULT '',
    fingerprint TEXT NOT NULL DEFAULT '',
    checkpoint INTEGER NOT NULL DEFAULT 0,
    last_batch TEXT NOT NULL DEFAULT '',
    pending_batch TEXT NOT NULL DEFAULT '',
    rebuilding INTEGER NOT NULL DEFAULT 1,
    reset_requested INTEGER NOT NULL DEFAULT 0,
    request TEXT NOT NULL DEFAULT ''
);
INSERT INTO {{prefix}}index(id) VALUES(1);

CREATE TABLE {{prefix}}targets (
    memory TEXT PRIMARY KEY,
    revision INTEGER NOT NULL,
    input_hash TEXT NOT NULL,
    indexed_revision INTEGER NOT NULL DEFAULT 0,
    indexed_hash TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT 'pending',
    force INTEGER NOT NULL DEFAULT 0,
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt INTEGER NOT NULL DEFAULT 0,
    error TEXT NOT NULL DEFAULT '',
    request TEXT NOT NULL DEFAULT ''
);
CREATE INDEX {{prefix}}targets_due ON {{prefix}}targets(state,next_attempt);

CREATE TABLE {{prefix}}points (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    memory TEXT NOT NULL,
    input_hash TEXT NOT NULL,
    ordinal INTEGER NOT NULL,
    start INTEGER NOT NULL,
    end INTEGER NOT NULL,
    section TEXT NOT NULL,
    generation TEXT NOT NULL,
    pending_batch TEXT NOT NULL DEFAULT ''
);
CREATE INDEX {{prefix}}points_memory ON {{prefix}}points(memory);
CREATE INDEX {{prefix}}points_pending ON {{prefix}}points(pending_batch) WHERE pending_batch<>'';
