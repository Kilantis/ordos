-- "hook" is renamed to "trigger" throughout. A workflow's trigger
-- subscriptions moved from the Go/JSON field IncomingHooks to Triggers; this
-- migration renames the stored key so already-published workflows and
-- unpublished drafts keep their subscriptions after upgrading.
UPDATE {{prefix}}workflows
SET spec = json_set(json_remove(spec, '$.IncomingHooks'), '$.Triggers', json_extract(spec, '$.IncomingHooks'))
WHERE json_extract(spec, '$.IncomingHooks') IS NOT NULL;

UPDATE {{prefix}}definitions_drafts
SET definitions = json_set(definitions,
    '$.Workflows', json((
        SELECT json_group_object(w.key, json_set(json_remove(w.value, '$.IncomingHooks'), '$.Triggers', json_extract(w.value, '$.IncomingHooks')))
        FROM json_each(definitions, '$.Workflows') w
    ))
)
WHERE EXISTS (
    SELECT 1 FROM json_each(definitions, '$.Workflows') w
    WHERE json_extract(w.value, '$.IncomingHooks') IS NOT NULL
);
