-- Operations on the same data share one permission: custom roles holding a
-- merged permission hold the permission that now covers its routes instead.
UPDATE {{prefix}}auth_custom_roles
SET permissions = (
    SELECT json_group_array(permission) FROM (
        SELECT CASE value
            WHEN 'definitions.drafts.presence.list' THEN 'definitions.drafts.get'
            WHEN 'definitions.drafts.presence.update' THEN 'definitions.drafts.update'
            WHEN 'definitions.drafts.revisions.get' THEN 'definitions.drafts.get'
            WHEN 'definitions.drafts.validate' THEN 'definitions.drafts.update'
            WHEN 'definitions.triggers.get' THEN 'definitions.get'
            WHEN 'definitions.triggers.list' THEN 'definitions.get'
            WHEN 'definitions.workflows.get' THEN 'definitions.get'
            WHEN 'definitions.workflows.list' THEN 'definitions.get'
            WHEN 'iam.bindings.principals.delete' THEN 'iam.bindings.update'
            WHEN 'iam.bindings.principals.get' THEN 'iam.bindings.get'
            WHEN 'iam.bindings.principals.update' THEN 'iam.bindings.update'
            WHEN 'iam.bindings.replaceAll' THEN 'iam.bindings.update'
            WHEN 'iam.bindings.roles.delete' THEN 'iam.bindings.update'
            WHEN 'iam.bindings.roles.get' THEN 'iam.bindings.get'
            WHEN 'iam.bindings.roles.update' THEN 'iam.bindings.update'
            WHEN 'iam.serviceAccounts.keys.get' THEN 'iam.serviceAccounts.get'
            WHEN 'iam.serviceAccounts.keys.list' THEN 'iam.serviceAccounts.get'
            WHEN 'project.selftest.get' THEN 'project.get'
            WHEN 'runs.activity.knowledge.get' THEN 'runs.activity.get'
            WHEN 'runs.activity.list' THEN 'runs.activity.get'
            WHEN 'runs.activity.memories.get' THEN 'runs.activity.get'
            WHEN 'runs.events.get' THEN 'runs.get'
            WHEN 'runs.input.get' THEN 'runs.get'
            WHEN 'runs.jobs.get' THEN 'runs.get'
            WHEN 'runs.jobs.list' THEN 'runs.get'
            WHEN 'runs.jobs.usage.get' THEN 'runs.get'
            WHEN 'runs.steps.stop' THEN 'runs.stop'
            WHEN 'runs.workflow.get' THEN 'runs.get'
            ELSE value
        END AS permission, MIN(key) AS position
        FROM json_each({{prefix}}auth_custom_roles.permissions)
        GROUP BY permission
        ORDER BY position
    )
)
WHERE EXISTS (
    SELECT 1 FROM json_each({{prefix}}auth_custom_roles.permissions)
    WHERE value IN (
        'definitions.drafts.presence.list',
        'definitions.drafts.presence.update',
        'definitions.drafts.revisions.get',
        'definitions.drafts.validate',
        'definitions.triggers.get',
        'definitions.triggers.list',
        'definitions.workflows.get',
        'definitions.workflows.list',
        'iam.bindings.principals.delete',
        'iam.bindings.principals.get',
        'iam.bindings.principals.update',
        'iam.bindings.replaceAll',
        'iam.bindings.roles.delete',
        'iam.bindings.roles.get',
        'iam.bindings.roles.update',
        'iam.serviceAccounts.keys.get',
        'iam.serviceAccounts.keys.list',
        'project.selftest.get',
        'runs.activity.knowledge.get',
        'runs.activity.list',
        'runs.activity.memories.get',
        'runs.events.get',
        'runs.input.get',
        'runs.jobs.get',
        'runs.jobs.list',
        'runs.jobs.usage.get',
        'runs.steps.stop',
        'runs.workflow.get'
    )
);
