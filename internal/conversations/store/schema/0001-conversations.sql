-- One row per conversation. It only grows, until it is closed.
CREATE TABLE ordos_conversations (
    sequence INTEGER PRIMARY KEY AUTOINCREMENT,
    id TEXT NOT NULL UNIQUE,
    source TEXT NOT NULL CHECK (source IN ('acp', 'upload')),
    title TEXT NOT NULL,
    agent TEXT NOT NULL,
    author TEXT NOT NULL,
    element_type TEXT NOT NULL,
    element_id TEXT NOT NULL,
    -- Empty when the conversation does not come from a run.
    run TEXT NOT NULL,
    workflow TEXT NOT NULL,
    step TEXT NOT NULL,
    job TEXT NOT NULL,
    job_run TEXT NOT NULL,
    -- The command whose agent a worker followed.
    command INTEGER,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    messages INTEGER NOT NULL,
    bytes INTEGER NOT NULL,
    -- How many messages arrived, those left out for their size included.
    received INTEGER NOT NULL,
    truncated INTEGER NOT NULL DEFAULT 0,
    stop_reason TEXT NOT NULL,
    closed INTEGER NOT NULL DEFAULT 0,
    -- Set once the messages are in the file of the namespace
    -- conversation/<id> instead of ordos_conversation_messages.
    archived INTEGER NOT NULL DEFAULT 0
);
-- Also used to close all conversations of a job. Uploads have a NULL
-- command, so the same job can upload more than one conversation.
CREATE UNIQUE INDEX ordos_conversations_by_command ON ordos_conversations(job_run, command);
CREATE INDEX ordos_conversations_by_run ON ordos_conversations(run, sequence);
CREATE INDEX ordos_conversations_by_element ON ordos_conversations(element_type, element_id, sequence);
CREATE INDEX ordos_conversations_to_archive ON ordos_conversations(sequence) WHERE closed = 1 AND archived = 0;

-- The messages of the conversations that are not archived, as JSON.
CREATE TABLE ordos_conversation_messages (
    conversation TEXT NOT NULL REFERENCES ordos_conversations(id) ON DELETE CASCADE,
    number INTEGER NOT NULL,
    content TEXT NOT NULL,
    PRIMARY KEY (conversation, number)
);
