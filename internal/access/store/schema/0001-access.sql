-- Passwords are stored as hashes; the initial identity and its marker commit together.
CREATE TABLE {{prefix}}auth_identities (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('user', 'service')),
    name TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    password BLOB,
    public_id TEXT NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX {{prefix}}auth_service_public_id ON {{prefix}}auth_identities(public_id) WHERE kind = 'service';

-- Role assignments for accounts, federated identities, workflows and jobs. Empty fields impose no limit.
CREATE TABLE {{prefix}}auth_bindings (
    principal TEXT NOT NULL,
    role TEXT NOT NULL,
    prefix TEXT NOT NULL,
    element_type TEXT NOT NULL,
    created INTEGER NOT NULL,
    created_by TEXT NOT NULL,
    PRIMARY KEY (principal, role, prefix, element_type)
) WITHOUT ROWID;

CREATE INDEX {{prefix}}auth_bindings_role ON {{prefix}}auth_bindings(role);

CREATE TABLE {{prefix}}auth_identities_initialization (
    initialized INTEGER PRIMARY KEY CHECK (initialized = 1)
);

CREATE TABLE {{prefix}}auth_assertions (
    account_id TEXT NOT NULL REFERENCES {{prefix}}auth_identities(id) ON DELETE CASCADE,
    assertion_id TEXT NOT NULL,
    expires INTEGER NOT NULL,
    PRIMARY KEY (account_id, assertion_id)
);

CREATE TABLE {{prefix}}auth_attempt_secrets (
    execution_id TEXT PRIMARY KEY,
    ciphertext BLOB NOT NULL
);

CREATE TABLE {{prefix}}auth_identities_devices (
    token_hash BLOB PRIMARY KEY,
    user_code TEXT UNIQUE NOT NULL,
    expires INTEGER NOT NULL,
    browser_session TEXT REFERENCES {{prefix}}auth_sessions(id) ON DELETE CASCADE
);

CREATE TABLE {{prefix}}auth_keys (
    account_id TEXT NOT NULL REFERENCES {{prefix}}auth_identities(id) ON DELETE CASCADE,
    key_id TEXT NOT NULL,
    public_key BLOB NOT NULL,
    PRIMARY KEY (account_id, key_id)
);

-- Only the password is sealed; host and username remain readable to operators.
CREATE TABLE {{prefix}}auth_registries (
    host TEXT PRIMARY KEY,
    username TEXT NOT NULL,
    ciphertext BLOB NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE {{prefix}}auth_secret_audit (
    id INTEGER PRIMARY KEY,
    actor TEXT NOT NULL,
    operation TEXT NOT NULL,
    key TEXT NOT NULL,
    at INTEGER NOT NULL
);

CREATE TABLE {{prefix}}auth_secrets (
    key TEXT PRIMARY KEY,
    ciphertext BLOB NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE {{prefix}}auth_sessions (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES {{prefix}}auth_identities(id) ON DELETE CASCADE,
    key_id TEXT,
    token_hash BLOB UNIQUE NOT NULL,
    csrf_hash BLOB,
    created INTEGER NOT NULL,
    expires INTEGER NOT NULL
);

CREATE TABLE {{prefix}}auth_signing_keys (
    id TEXT PRIMARY KEY,
    ciphertext BLOB NOT NULL,
    created_at INTEGER NOT NULL,
    retired_at INTEGER
);

CREATE INDEX {{prefix}}auth_assertions_expiry ON {{prefix}}auth_assertions(expires);

CREATE INDEX {{prefix}}auth_sessions_account ON {{prefix}}auth_sessions(account_id);

CREATE INDEX {{prefix}}auth_sessions_expiry ON {{prefix}}auth_sessions(expires);

CREATE UNIQUE INDEX {{prefix}}auth_signing_active ON {{prefix}}auth_signing_keys ((1)) WHERE retired_at IS NULL;

CREATE TABLE {{prefix}}auth_custom_roles (
    name TEXT PRIMARY KEY,
    permissions TEXT NOT NULL,
    created INTEGER NOT NULL,
    updated INTEGER NOT NULL
);

CREATE TABLE {{prefix}}auth_federations (
    id TEXT PRIMARY KEY,
    name TEXT,
    issuer TEXT NOT NULL UNIQUE,
    discovery_url TEXT,
    audiences TEXT NOT NULL,
    ca_bundle TEXT,
    attribute_mapping TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    created INTEGER NOT NULL,
    updated INTEGER NOT NULL
);

CREATE TABLE {{prefix}}auth_workload_keys (
    id TEXT PRIMARY KEY,
    ciphertext BLOB NOT NULL,
    public_key BLOB NOT NULL,
    created_at INTEGER NOT NULL,
    retired_at INTEGER
);

CREATE UNIQUE INDEX {{prefix}}auth_workload_active ON {{prefix}}auth_workload_keys ((1)) WHERE retired_at IS NULL;

-- Non-secret configuration, stored as plain text.
CREATE TABLE {{prefix}}auth_parameters (
    name TEXT PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    updated_by TEXT NOT NULL
);

-- Values captured for an attempt, separate from its encrypted secrets.
CREATE TABLE {{prefix}}auth_attempt_parameters (
    execution_id TEXT PRIMARY KEY,
    content TEXT NOT NULL
);
