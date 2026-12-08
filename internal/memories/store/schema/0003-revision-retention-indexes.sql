CREATE INDEX {{prefix}}activity_revision ON {{prefix}}activity(memory, revision);
CREATE INDEX {{prefix}}activity_before_revision ON {{prefix}}activity(memory, before_revision);
CREATE INDEX {{prefix}}reads_revision ON {{prefix}}reads(memory, revision);
