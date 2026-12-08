-- Names identify entries and determine pagination order. Callers choose
-- increasing names when pagination should follow creation order.
CREATE TABLE entries (
	name TEXT PRIMARY KEY,
	state TEXT NOT NULL,
	at TEXT NOT NULL
);

-- Support state-filtered pagination in descending name order.
CREATE INDEX entries_by_state ON entries (state, name DESC);
