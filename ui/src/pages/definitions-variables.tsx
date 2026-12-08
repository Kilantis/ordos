import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { ReactElement } from "react";
import { useNavigate } from "@tanstack/react-router";
import { parseDocument, stringify } from "yaml";
import { Button } from "../../../design-system/src/components/Button";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Close } from "../../../design-system/src/components/icons";
import type { Definitions } from "../api/api";
import { Note } from "../parts/note";
import { PageActions } from "../shell/actions";
import { usePermissions } from "../shell/permissions";
import { useEditorActions, useLeaveGuard } from "./definitions-actions";
import { DefinitionsBar } from "./definitions-bar";
import { ConflictPanel } from "./definitions-conflicts";
import {
  conflictAuthor,
  useDraftEditing,
  type EditorHandle,
} from "./definitions-sync";
import { DefinitionsTabs } from "./definitions-tabs";
import { useDefinitionsView, versionSearch } from "./definitions-versions";
import type { VersionParam } from "./definitions-versions";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./definitions-variables.css";

type Variables = Record<string, string>;
interface Row {
  name: string;
  value: string;
}

// The variables of definitions, common to all their workflows.
export function variablesOf(definitions: Definitions | undefined): Variables {
  return definitions?.variables ?? {};
}

// The definitions with these variables, without the field when there are none.
function withVariables(
  definitions: Definitions,
  variables: Variables,
): Definitions {
  const { variables: _, ...rest } = definitions;
  return Object.keys(variables).length ? { ...rest, variables } : rest;
}

function rowsOf(variables: Variables): Row[] {
  return Object.entries(variables)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, value]) => ({ name, value }));
}

// Why the server would refuse a variable name, which follows the rules of
// project variables: 1 to 200 bytes without surrounding whitespace.
function nameProblem(
  name: string,
  rows: Row[],
  text: (typeof messages)["en"],
): string | undefined {
  if (name === "") return text.nameRequired;
  if (name.trim() !== name) return text.nameSpaces;
  if (new TextEncoder().encode(name).length > 200) return text.nameTooLong;
  if (rows.filter((row) => row.name === name).length > 1)
    return text.nameTwice(name);
  return undefined;
}

// The YAML form of variables, as in a definitions folder.
function variablesYAML(variables: Variables): string {
  return stringify({ type: "variables", variables });
}

function readVariablesYAML(source: string): Variables {
  const document = parseDocument(source, { uniqueKeys: true });
  if (document.errors.length) throw document.errors[0];
  const value = document.toJS({ maxAliasCount: 50 }) as unknown;
  if (value === null || typeof value !== "object" || Array.isArray(value))
    throw new Error("type: variables");
  const fragment = value as { type?: unknown; variables?: unknown };
  if (fragment.type !== "variables") throw new Error("type: variables");
  for (const key of Object.keys(fragment))
    if (!["type", "variables"].includes(key)) throw new Error(key);
  const variables = fragment.variables ?? {};
  if (typeof variables !== "object" || Array.isArray(variables))
    throw new Error("variables");
  const result = Object.fromEntries(
    Object.entries(variables as object).map(([name, value]) => {
      if (typeof value !== "string") throw new Error(name);
      return [name, value];
    }),
  );
  return result;
}

// The variables of the draft or version shown, common to all its workflows:
// a list of names and values, edited in place in a draft, or as YAML.
export function DefinitionsVariables({
  version,
}: {
  version?: VersionParam;
}): ReactElement {
  const text = useMessages(messages);
  const can = usePermissions();
  const view = useDefinitionsView(version);
  const navigate = useNavigate();
  // The rows being edited; undefined while the variables shown are kept.
  const [edits, setEdits] = useState<Row[]>();
  const [yamlShown, setYamlShown] = useState(false);
  const [source, setSource] = useState<{ text: string; error: string }>();
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState<{
    text: string;
    error: boolean;
  }>();

  useEffect(() => {
    if (view.redirect)
      void navigate({
        to: "/definition-variables",
        search: {},
        replace: true,
      });
  }, [view.redirect, navigate]);

  const draft = view.choice === "draft" ? view.draft : undefined;
  const editable =
    draft !== undefined && !view.readOnly && !!can("definitions.drafts.update");
  const upstream = useMemo(
    () =>
      editable && draft
        ? { draft, definitions: draft.definitions, version: view.current }
        : undefined,
    [editable, draft, view.current],
  );
  const editor = useRef<EditorHandle | null>(null);
  const editing = useDraftEditing({
    upstream,
    dirty: edits !== undefined,
    hold: !!source?.error,
    editor,
  });
  // The variables the edits build on: the draft as last merged.
  const current = editable
    ? (editing.base?.definitions ?? view.shown)
    : view.shown;
  const shownVariables = variablesOf(current);
  const shownRows = useMemo(() => rowsOf(shownVariables), [shownVariables]);
  const rows = edits ?? shownRows;
  const problems = rows.map((row) => nameProblem(row.name, rows, text));
  const edited: Variables = Object.fromEntries(
    rows.map((row) => [row.name, row.value]),
  );
  const dirty =
    edits !== undefined &&
    JSON.stringify(rowsOf(edited)) !== JSON.stringify(shownRows);
  const blocked = source?.error
    ? text.invalidYaml
    : problems.some(Boolean)
      ? text.fixNames
      : undefined;

  // The merge reads the edits between renders.
  const editsRef = useRef(edits);
  editsRef.current = edits;
  const blockedRef = useRef(blocked);
  blockedRef.current = blocked;
  function contents(base: Definitions): Definitions {
    const rows = editsRef.current;
    if (rows === undefined) return withVariables(base, variablesOf(base));
    if (blockedRef.current) throw new Error(blockedRef.current);
    return withVariables(
      base,
      Object.fromEntries(rows.map((row) => [row.name, row.value])),
    );
  }
  useLayoutEffect(() => {
    if (!editable) return;
    editor.current = {
      contents,
      show: (next, base) => {
        const rows = rowsOf(variablesOf(next));
        const same =
          JSON.stringify(rows) === JSON.stringify(rowsOf(variablesOf(base)));
        editsRef.current = same ? undefined : rows;
        setEdits(editsRef.current);
        setSource(undefined);
      },
      normalize: (definitions) =>
        withVariables(definitions, variablesOf(definitions)),
      save: async () => {
        await save();
      },
    };
    return () => {
      editor.current = null;
    };
  });

  function reset(): void {
    setEdits(undefined);
    setSource(undefined);
    setMessage(undefined);
    editing.restart();
  }

  // Save the edits, merged with what others saved since; competing changes
  // open the conflict panel.
  async function save(): Promise<boolean> {
    if (!draft || saving || blocked) return false;
    setSaving(true);
    setMessage(undefined);
    try {
      const outcome = await editing.save(contents);
      if ("saved" in outcome) {
        setEdits(undefined);
        setSource(undefined);
        if (outcome.merged) setMessage({ text: outcome.merged, error: false });
        return true;
      }
      if ("failed" in outcome)
        setMessage({ text: outcome.failed, error: true });
      return false;
    } finally {
      setSaving(false);
    }
  }

  useEditorActions({
    dirty: editable && (dirty || !!source?.error),
    saving,
    blocked,
    state: editable && dirty ? text.unsaved : undefined,
    editable,
    save: () => void save(),
    cancel: reset,
    yaml: {
      shown: yamlShown,
      available: true,
      show: (shown) => {
        if (!shown && source?.error) return;
        if (!shown) setSource(undefined);
        setYamlShown(shown);
      },
    },
  });

  const leaveGuard = useLeaveGuard(
    editable && (dirty || !!source?.error),
    save,
    reset,
  );

  if (!view.loaded || !view.published)
    return view.error ? (
      <Note error>{view.error}</Note>
    ) : (
      <Note>{text.reading}</Note>
    );

  function go(next: VersionParam | undefined, changes = false): void {
    void navigate(
      changes
        ? {
            to: "/workflows",
            search: { workflow: "", ...versionSearch(next), changes: true },
          }
        : { to: "/definition-variables", search: versionSearch(next) },
    );
  }

  function edit(next: Row[]): void {
    setEdits(next);
    setMessage(undefined);
  }

  return (
    <>
      {leaveGuard}
      <DefinitionsBar
        view={{ ...view, published: view.published }}
        setVersion={(next) => go(next)}
        changes={false}
        setChanges={(open) => open && go(version, true)}
        unsaved={dirty}
        reset={reset}
        conflicts={
          !editable || editing.conflicts.length === 0
            ? undefined
            : {
                count: editing.conflicts.length,
                who: conflictAuthor(editing.conflicts, editing.me),
                open: editing.openPanel,
              }
        }
      />
      <DefinitionsTabs
        tab="variables"
        version={version}
        view={view}
        shown={current}
      />
      <ConflictPanel editing={editing} />
      {editable && !yamlShown && (
        <PageActions>
          <Button
            variant="quiet"
            disabled={saving}
            onClick={() => edit([...rows, { name: "", value: "" }])}
          >
            {text.add}
          </Button>
        </PageActions>
      )}
      <section className="definitions-variables" aria-label={text.variables}>
        {editable && editing.notice && (
          <div className="definitions-variables__update" role="status">
            <p>{editing.notice}</p>
            <IconButton label={text.dismiss} onClick={editing.dismiss}>
              <Close size={16} />
            </IconButton>
          </div>
        )}
        {message && (
          <p
            className={message.error ? "draft-bar__failure" : "sub"}
            role={message.error ? "alert" : "status"}
          >
            {message.text}
          </p>
        )}
        {yamlShown ? (
          <div className="definitions-variables__yaml">
            <textarea
              aria-label={text.yaml}
              spellCheck={false}
              readOnly={!editable || saving}
              value={source?.text ?? variablesYAML(edited)}
              onChange={(event) => {
                const next = event.target.value;
                try {
                  edit(rowsOf(readVariablesYAML(next)));
                  setSource({ text: next, error: "" });
                } catch (error) {
                  setSource({
                    text: next,
                    error: error instanceof Error ? error.message : "YAML",
                  });
                }
              }}
            />
            {source?.error && (
              <p className="ds-field__error" role="alert">
                {text.invalidYaml} {source.error}
              </p>
            )}
          </div>
        ) : rows.length === 0 ? (
          <Note>{text.none}</Note>
        ) : (
          <table className="definitions-variables__table">
            <thead>
              <tr>
                <th scope="col">{text.name}</th>
                <th scope="col">{text.value}</th>
                {editable && (
                  <th scope="col">
                    <span className="ds-visually-hidden">{text.actions}</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {rows.map((row, at) =>
                editable ? (
                  <tr key={at}>
                    <td>
                      <input
                        disabled={saving}
                        value={row.name}
                        aria-label={text.nameOf(at + 1)}
                        aria-invalid={problems[at] ? true : undefined}
                        spellCheck={false}
                        onChange={(event) =>
                          edit(
                            rows.map((one, index) =>
                              index === at
                                ? { ...one, name: event.target.value }
                                : one,
                            ),
                          )
                        }
                      />
                      {problems[at] && (
                        <span className="ds-field__error">{problems[at]}</span>
                      )}
                    </td>
                    <td>
                      <textarea
                        rows={1}
                        disabled={saving}
                        value={row.value}
                        aria-label={text.valueOf(at + 1)}
                        spellCheck={false}
                        onChange={(event) =>
                          edit(
                            rows.map((one, index) =>
                              index === at
                                ? { ...one, value: event.target.value }
                                : one,
                            ),
                          )
                        }
                      />
                    </td>
                    <td>
                      <Button
                        variant="quiet"
                        disabled={saving}
                        aria-label={text.removeOf(row.name || String(at + 1))}
                        onClick={() =>
                          edit(rows.filter((_, index) => index !== at))
                        }
                      >
                        {text.remove}
                      </Button>
                    </td>
                  </tr>
                ) : (
                  <tr key={row.name}>
                    <td>
                      <code>{row.name}</code>
                    </td>
                    <td className="definitions-variables__value">
                      {row.value}
                    </td>
                  </tr>
                ),
              )}
            </tbody>
          </table>
        )}
      </section>
    </>
  );
}

const messages = defineMessages({
  en: {
    reading: "Reading the definitions…",
    variables: "Variables",
    name: "Name",
    value: "Value",
    actions: "Actions",
    nameOf: (n: number) => `Name of variable ${n}`,
    valueOf: (n: number) => `Value of variable ${n}`,
    removeOf: (name: string) => `Remove variable ${name}`,
    remove: "Remove",
    add: "Add a variable",
    none: "No variables.",
    yaml: "YAML of the variables",
    invalidYaml: "Invalid YAML:",
    fixNames: "Correct the variable names first.",
    nameRequired: "Enter a name.",
    nameSpaces: "No space at the start or end.",
    nameTooLong: "At most 200 bytes.",
    nameTwice: (name: string) => `${name} is used twice.`,
    unsaved: "Unsaved changes",
    dismiss: "Dismiss this message",
  },
  fr: {
    reading: "Lecture des définitions…",
    variables: "Variables",
    name: "Nom",
    value: "Valeur",
    actions: "Actions",
    nameOf: (n) => `Nom de la variable ${n}`,
    valueOf: (n) => `Valeur de la variable ${n}`,
    removeOf: (name) => `Retirer la variable ${name}`,
    remove: "Retirer",
    add: "Ajouter une variable",
    none: "Aucune variable.",
    yaml: "YAML des variables",
    invalidYaml: "YAML invalide :",
    fixNames: "Corrigez d'abord les noms des variables.",
    nameRequired: "Saisissez un nom.",
    nameSpaces: "Pas d'espace au début ni à la fin.",
    nameTooLong: "200 octets au plus.",
    nameTwice: (name) => `${name} est utilisé deux fois.`,
    unsaved: "Modifications non enregistrées",
    dismiss: "Masquer ce message",
  },
});
