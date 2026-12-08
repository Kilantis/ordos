ALTER TABLE ordos_resource_object_metas RENAME TO ordos_resource_object_metadata;
UPDATE ordos_resource_operations SET operation = 'metadata' WHERE operation = 'metas';
