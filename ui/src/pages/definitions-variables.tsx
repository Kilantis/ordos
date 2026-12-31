import {
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import type { ReactElement } from "react";
import { useNavigate } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Close } from "../../../design-system/src/components/icons";
import { Picker } from "../../../design-system/src/components/Picker";
import type { Definitions } from "../api/api";
import { Note } from "../parts/note";
import { PageActions } from "../shell/actions";
import { useAllowed } from "../shell/permissions";
import { useEditorActions, useLeaveGuard } from "./definitions-actions";
import { DefinitionsBar } from "./definitions-bar";
import { ConflictPanel } from "./definitions-conflicts";
import {
  conflictAuthor,
  useDraftEditing,
  type EditorHandle,
} from "./definitions-sync";
import { Experiments, withNewExperiment } from "./definitions-experiments";
import { DefinitionsTabs } from "./definitions-tabs";
import {
  formOf,
  formProblems,
  readVariablesYAML,
  sameSet,
  setOf,
  variableSetOf,
  variablesYAML,
  withVariableSet,
} from "./definitions-variable-set";
import type {
  FormProblems,
  VariableForm,
  VariableRow,
} from "./definitions-variable-set";
import { useDefinitionsView, versionSearch } from "./definitions-versions";
import type { VersionParam } from "./definitions-versions";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./definitions-variables.css";

// The variables of the draft or version shown, common to all its workflows:
// a list of names and values, edited in place in a draft, or as YAML. An
// experiment gives a variable one value per arm.
export function DefinitionsVariables({
  version,
}: {
  version?: VersionParam;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed();
  const view = useDefinitionsView(version);
  const navigate = useNavigate();
  // The form being edited; undefined while the variables shown are kept.
  const [edits, setEdits] = useState<VariableForm>();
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
    draft !== undefined && !view.readOnly && !!can("save-definitions-draft");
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
  const form = edits ?? formOf(variableSetOf(current));
  const { rows, experiments } = form;
  const problems = formProblems(form);
  const dirty =
    edits !== undefined &&
    (problems.any || !sameSet(setOf(edits), variableSetOf(current)));
  const blocked = source?.error
    ? text.invalidYaml
    : problems.any
      ? text.fixProblems
      : undefined;

  // The merge reads the edits between renders.
  const editsRef = useRef(edits);
  editsRef.current = edits;
  const blockedRef = useRef(blocked);
  blockedRef.current = blocked;
  function contents(base: Definitions): Definitions {
    const form = editsRef.current;
    if (form === undefined) return withVariableSet(base, variableSetOf(base));
    if (blockedRef.current) throw new Error(blockedRef.current);
    return withVariableSet(base, setOf(form));
  }
  useLayoutEffect(() => {
    if (!editable) return;
    editor.current = {
      contents,
      show: (next, base) => {
        const set = variableSetOf(next);
        editsRef.current = sameSet(set, variableSetOf(base))
          ? undefined
          : formOf(set);
        setEdits(editsRef.current);
        setSource(undefined);
      },
      normalize: (definitions) =>
        withVariableSet(definitions, variableSetOf(definitions)),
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
      available: yamlShown || !problems.any,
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

  if (!view.loaded || !view.shown)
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

  function edit(next: VariableForm): void {
    setEdits(next);
    setMessage(undefined);
  }

  function editRow(at: number, next: Partial<VariableRow>): void {
    edit({
      ...form,
      rows: rows.map((row, index) =>
        index === at ? { ...row, ...next } : row,
      ),
    });
  }

  return (
    <>
      {leaveGuard}
      <DefinitionsBar
        view={view}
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
            onClick={() => edit(withNewExperiment(form))}
          >
            {text.addExperiment}
          </Button>
          <Button
            variant="quiet"
            disabled={saving}
            onClick={() =>
              edit({
                ...form,
                rows: [...rows, { name: "", value: "", arms: {} }],
              })
            }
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
              value={source?.text ?? variablesYAML(setOf(form))}
              onChange={(event) => {
                const next = event.target.value;
                try {
                  edit(formOf(readVariablesYAML(next)));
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
                  <tr key={at} className="definitions-variables__row">
                    <td>
                      <input
                        disabled={saving}
                        value={row.name}
                        aria-label={text.nameOf(at + 1)}
                        aria-invalid={problems.rows[at].name ? true : undefined}
                        spellCheck={false}
                        onChange={(event) =>
                          editRow(at, { name: event.target.value })
                        }
                      />
                      {problems.rows[at].name && (
                        <span className="ds-field__error">
                          {problems.rows[at].name}
                        </span>
                      )}
                    </td>
                    <td>
                      <VariableValue
                        n={at + 1}
                        row={row}
                        experiments={experiments}
                        problems={problems.rows[at]}
                        saving={saving}
                        change={(next) => editRow(at, next)}
                      />
                    </td>
                    <td>
                      <Button
                        variant="quiet"
                        disabled={saving}
                        aria-label={text.removeOf(row.name || String(at + 1))}
                        onClick={() =>
                          edit({
                            ...form,
                            rows: rows.filter((_, index) => index !== at),
                          })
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
                      {row.experiment === undefined ? (
                        row.value
                      ) : (
                        <>
                          <span className="sub">
                            {text.perArm(row.experiment)}
                          </span>
                          <dl className="definitions-variables__arms">
                            {Object.entries(row.arms).map(([arm, value]) => (
                              <div key={arm}>
                                <dt>{arm}</dt>
                                <dd>{value}</dd>
                              </div>
                            ))}
                          </dl>
                        </>
                      )}
                    </td>
                  </tr>
                ),
              )}
            </tbody>
          </table>
        )}
        {!yamlShown && (
          <Experiments
            form={form}
            problems={problems.experiments}
            editable={editable}
            saving={saving}
            change={edit}
            comparable={
              can("query-run-statistics")
                ? Object.keys(view.published?.experiments ?? {})
                : []
            }
          />
        )}
      </section>
    </>
  );
}

// The value of a variable being edited, or one value per arm of the experiment
// that gives it.
function VariableValue({
  n,
  row,
  experiments,
  problems,
  saving,
  change,
}: {
  n: number;
  row: VariableRow;
  experiments: VariableForm["experiments"];
  problems: FormProblems["rows"][number];
  saving: boolean;
  change: (next: Partial<VariableRow>) => void;
}): ReactElement {
  const text = useMessages(messages);
  const id = useId();
  const experiment = experiments.find((one) => one.key === row.experiment);
  // The arms of the experiment, then those only the variable has.
  const arms = [
    ...(experiment?.arms ?? []),
    ...Object.keys(row.arms)
      .filter((key) => !experiment?.arms.some((arm) => arm.key === key))
      .map((key) => ({ key, name: key })),
  ];
  function choose(key: string): void {
    const values = arms.map((arm) =>
      Object.hasOwn(row.arms, arm.key) ? row.arms[arm.key] : undefined,
    );
    const first =
      row.experiment === undefined
        ? row.value
        : (values.find((value) => value !== undefined) ?? "");
    const next = experiments.find((one) => one.key === key);
    change(
      next
        ? {
            experiment: key,
            arms: Object.fromEntries(next.arms.map((arm) => [arm.key, first])),
          }
        : { experiment: undefined, value: first, arms: {} },
    );
  }
  return (
    <div className="definitions-variables__edit">
      {(experiments.length > 0 || row.experiment !== undefined) && (
        <Picker
          id={id}
          aria-label={text.sourceOf(n)}
          disabled={saving}
          value={row.experiment ?? ""}
          onValueChange={choose}
          options={[
            { value: "", label: text.oneValue },
            ...experiments.map((one, at) => ({
              value: one.key,
              label: text.perArm(one.name || String(at + 1)),
            })),
            ...(row.experiment !== undefined && !experiment
              ? [{ value: row.experiment, label: text.perArm(row.experiment) }]
              : []),
          ]}
        />
      )}
      {problems.experiment && (
        <span className="ds-field__error">{problems.experiment}</span>
      )}
      {row.experiment === undefined ? (
        <textarea
          rows={1}
          disabled={saving}
          value={row.value}
          aria-label={text.valueOf(n)}
          spellCheck={false}
          onChange={(event) => change({ value: event.target.value })}
        />
      ) : (
        arms.map((arm) => (
          <div key={arm.key} className="definitions-variables__arm">
            <label htmlFor={`${id}-${arm.key}`}>{arm.name || "—"}</label>
            <textarea
              id={`${id}-${arm.key}`}
              rows={1}
              disabled={saving}
              value={Object.hasOwn(row.arms, arm.key) ? row.arms[arm.key] : ""}
              aria-label={text.valueInArm(n, arm.name)}
              aria-invalid={problems.arms[arm.key] ? true : undefined}
              spellCheck={false}
              onChange={(event) =>
                change({
                  arms: { ...row.arms, [arm.key]: event.target.value },
                })
              }
            />
            {problems.arms[arm.key] && (
              <span className="ds-field__error">
                {problems.arms[arm.key]}
                {!experiment?.arms.some((one) => one.key === arm.key) && (
                  <Button
                    variant="quiet"
                    disabled={saving}
                    onClick={() => {
                      const { [arm.key]: _, ...rest } = row.arms;
                      change({ arms: rest });
                    }}
                  >
                    {text.remove}
                  </Button>
                )}
              </span>
            )}
          </div>
        ))
      )}
    </div>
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
    addExperiment: "Add an experiment",
    sourceOf: (n: number) => `What gives variable ${n} its value`,
    oneValue: "One value",
    perArm: (experiment: string) => `By arm of ${experiment}`,
    valueInArm: (n: number, arm: string) =>
      `Value of variable ${n}, arm ${arm}`,
    none: "No variables.",
    yaml: "YAML of the variables",
    invalidYaml: "Invalid YAML:",
    fixProblems: "Correct the variables and experiments first.",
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
    addExperiment: "Ajouter une expérience",
    sourceOf: (n) => `Ce qui donne sa valeur à la variable ${n}`,
    oneValue: "Une valeur",
    perArm: (experiment) => `Par bras de ${experiment}`,
    valueInArm: (n, arm) => `Valeur de la variable ${n}, bras ${arm}`,
    none: "Aucune variable.",
    yaml: "YAML des variables",
    invalidYaml: "YAML invalide :",
    fixProblems: "Corrigez d'abord les variables et les expériences.",
    unsaved: "Modifications non enregistrées",
    dismiss: "Masquer ce message",
  },
});
