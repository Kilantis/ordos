ALTER TABLE ordos_resource_operations ADD COLUMN group_id TEXT NOT NULL DEFAULT '';
ALTER TABLE ordos_resource_operations ADD COLUMN group_operation TEXT NOT NULL DEFAULT '';
ALTER TABLE ordos_resource_operations ADD COLUMN group_root TEXT NOT NULL DEFAULT '';
CREATE INDEX ordos_resource_operations_group ON ordos_resource_operations(run_id, group_id, id);
