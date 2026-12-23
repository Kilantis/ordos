-- Stop before rewriting a draft whose legacy triggers name missing workflows.
CREATE TEMP TRIGGER {{prefix}}check_draft_hook_targets
BEFORE UPDATE OF definitions ON {{prefix}}definitions_drafts
WHEN EXISTS (
    SELECT 1
    FROM json_each(OLD.definitions, '$.Endpoints') e,
         json_each(e.value, '$.triggers') t
    WHERE json_type(e.value, '$.triggers') = 'array'
      AND NOT EXISTS (
          SELECT 1 FROM json_each(OLD.definitions, '$.Workflows') w
          WHERE w.key = json_extract(t.value, '$.workflow')
      )
)
BEGIN
    SELECT RAISE(ABORT, 'Cannot migrate hook subscriptions: a draft trigger references a missing workflow. Repair the draft with the previous server version before upgrading.');
END;

-- Preserve unpublished edits when converting trigger arrays to named triggers.
UPDATE {{prefix}}definitions_drafts
SET definitions = json_set(definitions,
    '$.Workflows', json((
        SELECT json_group_object(w.key, json_set(w.value, '$.IncomingHooks', json((
            SELECT json_group_array(json_object(
                'Endpoint', e.key,
                'Trigger', 'trigger-' || t.key,
                'Step', COALESCE(json_extract(t.value, '$.step'), '')
            ))
            FROM json_each(definitions, '$.Endpoints') e,
                 json_each(e.value, '$.triggers') t
            WHERE json_extract(t.value, '$.workflow') = w.key
        ))))
        FROM json_each(definitions, '$.Workflows') w
    )),
    '$.Endpoints', json((
        SELECT json_group_object(e.key, json_set(e.value, '$.triggers', json((
            SELECT json_group_object('trigger-' || t.key,
                json_remove(t.value, '$.workflow', '$.step'))
            FROM json_each(e.value, '$.triggers') t
        ))))
        FROM json_each(definitions, '$.Endpoints') e
    ))
)
WHERE EXISTS (
    SELECT 1 FROM json_each(definitions, '$.Endpoints') e
    WHERE json_type(e.value, '$.triggers') = 'array'
);

DROP TRIGGER {{prefix}}check_draft_hook_targets;
