-- Listing roles requires iam.roles.list and reading one iam.roles.get. Custom
-- roles that assign roles keep listing them; custom roles that change roles
-- keep listing and reading them.
UPDATE {{prefix}}auth_custom_roles
SET permissions = (
    SELECT json_group_array(permission) FROM (
        SELECT value AS permission, key AS position FROM json_each(permissions)
        UNION ALL
        SELECT 'iam.roles.list', 1000000
        WHERE NOT EXISTS (SELECT 1 FROM json_each(permissions) WHERE value = 'iam.roles.list')
        UNION ALL
        SELECT 'iam.roles.get', 1000001
        WHERE NOT EXISTS (SELECT 1 FROM json_each(permissions) WHERE value = 'iam.roles.get')
          AND EXISTS (
              SELECT 1 FROM json_each(permissions)
              WHERE value IN ('iam.roles.update', 'iam.roles.delete')
          )
        ORDER BY position
    )
)
WHERE EXISTS (
    SELECT 1 FROM json_each(permissions)
    WHERE value IN ('iam.bindings.update', 'iam.roles.update', 'iam.roles.delete')
);
