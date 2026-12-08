-- One row holds the latest check. A check outlives the run it observed, which
-- is removed once its stages are settled, so the report is the only trace kept.
CREATE TABLE {{prefix}}selftest_report (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    value TEXT NOT NULL
);
