-- Only the project and element scopes remain. Entries in the former run and
-- workflow scopes are removed with everything that refers to them, and the
-- vector index is rebuilt so it holds no passages of removed entries.
UPDATE {{prefix}}index SET reset_requested=1 WHERE EXISTS(SELECT id FROM {{prefix}}entries WHERE scope GLOB 'run/*' OR scope GLOB 'workflow/*');
DELETE FROM {{prefix}}points WHERE memory IN (SELECT id FROM {{prefix}}entries WHERE scope GLOB 'run/*' OR scope GLOB 'workflow/*');
DELETE FROM {{prefix}}targets WHERE memory IN (SELECT id FROM {{prefix}}entries WHERE scope GLOB 'run/*' OR scope GLOB 'workflow/*');
DELETE FROM {{prefix}}revisions WHERE memory IN (SELECT id FROM {{prefix}}entries WHERE scope GLOB 'run/*' OR scope GLOB 'workflow/*');
DELETE FROM {{prefix}}reads WHERE memory IN (SELECT id FROM {{prefix}}entries WHERE scope GLOB 'run/*' OR scope GLOB 'workflow/*');
DELETE FROM {{prefix}}activity WHERE scope GLOB 'run/*' OR scope GLOB 'workflow/*' OR memory IN (SELECT id FROM {{prefix}}entries WHERE scope GLOB 'run/*' OR scope GLOB 'workflow/*');
DELETE FROM {{prefix}}mutations WHERE scope GLOB 'run/*' OR scope GLOB 'workflow/*' OR memory IN (SELECT id FROM {{prefix}}entries WHERE scope GLOB 'run/*' OR scope GLOB 'workflow/*');
DELETE FROM {{prefix}}entries WHERE scope GLOB 'run/*' OR scope GLOB 'workflow/*';
