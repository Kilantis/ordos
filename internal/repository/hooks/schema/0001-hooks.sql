-- Store authenticated webhook receipts after trigger evaluation. Preserve raw
-- body bytes as a BLOB; headers and trigger results are JSON documents.
-- Receipts have no automatic expiry and are paged by descending rowid.
CREATE TABLE received_hooks (
	id TEXT PRIMARY KEY,
	endpoint TEXT NOT NULL,
	path TEXT NOT NULL,
	at TEXT NOT NULL,
	headers TEXT NOT NULL,
	body BLOB,
	fault TEXT NOT NULL,
	triggered TEXT NOT NULL
);

-- SQLite indexes include rowid, supporting endpoint-filtered pagination in
-- insertion order. Arrival timestamps can tie or differ from completion order.
CREATE INDEX received_hooks_of_one_endpoint ON received_hooks (endpoint);
