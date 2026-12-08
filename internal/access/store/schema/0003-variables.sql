-- Non-secret configuration, stored as plain text.
CREATE TABLE {{prefix}}auth_variables (
    name TEXT PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    updated_by TEXT NOT NULL
);

-- Values captured for an attempt, separate from its encrypted secrets.
CREATE TABLE {{prefix}}auth_attempt_variables (
    execution_id TEXT PRIMARY KEY,
    content TEXT NOT NULL
);
