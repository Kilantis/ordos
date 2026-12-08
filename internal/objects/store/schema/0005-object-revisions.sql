ALTER TABLE ordos_resource_objects ADD COLUMN id TEXT NOT NULL DEFAULT '';
ALTER TABLE ordos_resource_objects ADD COLUMN revision INTEGER NOT NULL DEFAULT 1;
UPDATE ordos_resource_objects SET id=lower(hex(randomblob(16)));
CREATE UNIQUE INDEX ordos_resource_objects_id ON ordos_resource_objects(id);

CREATE TABLE ordos_resource_object_revisions (
    id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    object TEXT NOT NULL,
    blob TEXT NOT NULL,
    PRIMARY KEY (id, revision)
);
CREATE INDEX ordos_resource_object_revisions_blob ON ordos_resource_object_revisions(blob);
ALTER TABLE ordos_resource_operations ADD COLUMN object_id TEXT NOT NULL DEFAULT '';
ALTER TABLE ordos_resource_operations ADD COLUMN revision INTEGER NOT NULL DEFAULT 0;
ALTER TABLE ordos_resource_operations ADD COLUMN before_revision INTEGER NOT NULL DEFAULT 0;
CREATE INDEX ordos_resource_operations_version ON ordos_resource_operations(run_id,object_id,revision,before_revision);
