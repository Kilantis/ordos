ALTER TABLE {{prefix}}definitions_drafts ADD COLUMN revision INTEGER NOT NULL DEFAULT 1;
CREATE TABLE {{prefix}}definitions_draft_revisions (
    draft_id TEXT NOT NULL REFERENCES {{prefix}}definitions_drafts(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL,
    definitions TEXT NOT NULL,
    PRIMARY KEY (draft_id, revision)
);
INSERT INTO {{prefix}}definitions_draft_revisions (draft_id, revision, definitions)
SELECT id, revision, definitions FROM {{prefix}}definitions_drafts;
