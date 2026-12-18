-- Memories and knowledge keep only the project and element scopes: custom
-- roles lose the permissions of the former run and workflow routes.
UPDATE {{prefix}}auth_custom_roles
SET permissions = (
    SELECT json_group_array(value) FROM (
        SELECT value FROM json_each({{prefix}}auth_custom_roles.permissions)
        WHERE value NOT GLOB 'runs.memories.*' AND value NOT GLOB 'runs.knowledge.*'
            AND value NOT GLOB 'workflows.memories.*' AND value NOT GLOB 'workflows.knowledge.*'
        ORDER BY key
    )
)
WHERE EXISTS (
    SELECT 1 FROM json_each({{prefix}}auth_custom_roles.permissions)
    WHERE value GLOB 'runs.memories.*' OR value GLOB 'runs.knowledge.*'
        OR value GLOB 'workflows.memories.*' OR value GLOB 'workflows.knowledge.*'
);
