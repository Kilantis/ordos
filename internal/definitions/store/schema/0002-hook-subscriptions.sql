-- Triggers no longer name a workflow or starting step: a workflow now
-- declares the subscription itself, so one trigger can start several
-- workflows. This migration moves each already-published trigger's
-- "workflow" and "step" fields onto the workflow it named, as an
-- IncomingHooks entry, then removes both fields from the trigger. A
-- trigger's array position becomes its stable name "trigger-<index>",
-- since the array had no other identifier.
--
-- hook_workflows is untouched: it links the same (endpoint, workflow) pairs
-- either way, and the server fully recomputes it from the current
-- definitions on every publish.
UPDATE {{prefix}}workflows
SET spec = json_set(spec, '$.IncomingHooks', json((
    SELECT json_group_array(json_object(
        'Endpoint', e.id,
        'Trigger', 'trigger-' || t.key,
        'Step', COALESCE(json_extract(t.value, '$.step'), '')
    ))
    FROM {{prefix}}hook_endpoints e, json_each(json_extract(e.definition, '$.triggers')) t
    WHERE json_extract(t.value, '$.workflow') = {{prefix}}workflows.id
)))
WHERE EXISTS (
    SELECT 1
    FROM {{prefix}}hook_endpoints e, json_each(json_extract(e.definition, '$.triggers')) t
    WHERE json_extract(t.value, '$.workflow') = {{prefix}}workflows.id
);

UPDATE {{prefix}}hook_endpoints
SET definition = json_set(definition, '$.triggers', json((
    SELECT json_group_object('trigger-' || t.key, json_remove(t.value, '$.workflow', '$.step'))
    FROM json_each(json_extract(definition, '$.triggers')) t
)));
