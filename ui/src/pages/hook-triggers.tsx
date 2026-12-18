import { Table } from "../../../design-system/src/components/Table";
import { Plus } from "../../../design-system/src/components/icons";
import { FilterBar } from "../../../design-system/src/components/FilterBar";
import { SearchField } from "../../../design-system/src/components/SearchField";
import { Button } from "../../../design-system/src/components/Button";
import { useAllowed } from "../shell/permissions";
import { PageActions } from "../shell/actions";
import { ConfirmDialog } from "../../../design-system/src/components/Dialog";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Close } from "../../../design-system/src/components/icons";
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
import { parseDocument, stringify } from "yaml";
import type { DefinitionsVersionSummary } from "../api/api";
import { DefinitionsBar } from "./definitions-bar";
import { DefinitionsTabBar, DefinitionsTabs } from "./definitions-tabs";
import { useEditorActions, useLeaveGuard } from "./definitions-actions";
import { Menu } from "../../../design-system/src/components/Menu";
import { DefinitionsChanges } from "./definitions-changes";
import { ConflictPanel } from "./definitions-conflicts";
import { sameDefinition } from "./definitions-draft";
import {
  alsoEditingTriggers,
  openTriggers,
  showing,
  useDraftPresence,
} from "./definitions-presence";
import { conflictAuthor, useDraftEditing } from "./definitions-sync";
import type { EditorHandle } from "./definitions-sync";
import {
  lastChangeText,
  useDefinitionsView,
  versionSearch,
} from "./definitions-versions";
import type { VersionParam } from "./definitions-versions";
import { Disclosure } from "../../../design-system/src/components/Disclosure";
import { Note } from "../parts/note";
import { Choice, Text, TextArea } from "../parts/field";
import { YamlSourceEditor } from "../parts/yaml-source";
import { DefinitionId, FixedValue } from "../parts/definition-label";
import {
  idFixedText,
  idProblem,
  isNewId,
  nameProblem,
  savedName,
} from "./definition-names";
import type { YamlBuffer } from "../parts/yaml-source";
import {
  isTriggerDefinitions,
  type EndpointSpec,
} from "./workflow-contract";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { ScheduleOperations } from "./schedule-operations";
import { maxDescriptionChars } from "./workflow-info";
import "./hook-triggers.css";

export type TriggerDefinitions = Record<string, EndpointSpec>;

export function changeProofType(
  proof: EndpointSpec["proof"],
  type: EndpointSpec["proof"]["type"],
): EndpointSpec["proof"] {
  if (type === "none") return { type };
  if (type === "identity") return { type, roles: proof.roles ?? [] };
  const common = { type, header: proof.header, secret: proof.secret };
  return type === "hmac" ? { ...common, prefix: proof.prefix } : common;
}

export function triggerSelectionYAML(
  hooks: TriggerDefinitions,
  active: string,
): string {
  return stringify(active ? { id: active, ...hooks[active] } : hooks);
}

export function applyTriggerSource(
  hooks: TriggerDefinitions,
  active: string,
  text: string,
): { hooks: TriggerDefinitions; active: string } {
  const document = parseDocument(text, { uniqueKeys: true });
  if (document.errors.length) throw new Error(document.errors[0].message);
  const value: unknown = document.toJS({ maxAliasCount: 50 });
  if (!active) {
    if (!isTriggerDefinitions(value))
      throw new Error(messages[currentLanguage()].expectedEndpoints);
    return { hooks: withInternalTriggerDefaults(value), active: "" };
  }
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw new Error(messages[currentLanguage()].expectedEndpoint);
  const { id, ...endpoint } = value as Record<string, unknown>;
  if (typeof id !== "string" || !id)
    throw new Error(messages[currentLanguage()].missingId);
  if (!isTriggerDefinitions({ [id]: endpoint }))
    throw new Error(messages[currentLanguage()].expectedFields);
  const next = { ...hooks };
  if (id !== active && Object.hasOwn(hooks, id))
    throw new Error(messages[currentLanguage()].endpointExists(id));
  if (id !== active) delete next[active];
  next[id] = endpoint as unknown as EndpointSpec;
  return { hooks: withInternalTriggerDefaults(next), active: id };
}

// Internal sources can omit webhook fields in YAML.
function withInternalTriggerDefaults(hooks: TriggerDefinitions): TriggerDefinitions {
  return Object.fromEntries(
    Object.entries(hooks).map(([id, endpoint]) => [
      id,
      endpoint.source
        ? {
            ...endpoint,
            path: endpoint.path ?? "",
            proof: endpoint.proof ?? { type: "" },
            triggers: Object.fromEntries(
              Object.entries(endpoint.triggers).map(([name, trigger]) => [
                name,
                {
                  ...trigger,
                  when: trigger.when ?? "",
                  identifier: trigger.identifier ?? "",
                },
              ]),
            ),
          }
        : endpoint,
    ]),
  );
}

// The definitions as saved: names without surrounding spaces, absent when
// empty.
export function withSavedNames(
  hooks: TriggerDefinitions,
): TriggerDefinitions {
  return Object.fromEntries(
    Object.entries(hooks).map(([id, hook]) => {
      const { name, ...rest } = hook;
      const saved = savedName(name);
      return [id, saved ? { name: saved, ...rest } : rest];
    }),
  );
}

// The trigger definitions of the draft, or of a published version chosen
// with `version`, read-only; `changes` shows what the definitions change.
export function HookTriggers({
  endpoint = "",
  version,
  changes = false,
}: {
  endpoint?: string;
  version?: VersionParam;
  changes?: boolean;
} = {}): ReactElement {
  const view = useDefinitionsView(version);
  const navigate = useNavigate();
  const [local, setLocal] = useState<TriggerDefinitions>();
  // The edits, for the merge, which reads them between renders.
  const localRef = useRef(local);
  localRef.current = local;
  const [generation, setGeneration] = useState(0);
  const [notice, setNotice] = useState("");
  const [saving, setSaving] = useState(false);
  const [unsaved, setUnsaved] = useState(false);
  // The endpoint open, empty for the list.
  const [active, setActive] = useState(endpoint);
  // YAML waiting for correction: merges wait.
  const [held, setHeld] = useState(false);
  const text = useMessages(messages);
  const can = useAllowed();
  const readOnly = view.readOnly || can("save-definitions-draft") !== true;
  const editor = useRef<EditorHandle | null>(null);
  const upstream = useMemo(
    () =>
      view.loaded && !readOnly && view.draft
        ? {
            draft: view.draft,
            definitions: view.draft.definitions,
            version: view.current,
          }
        : undefined,
    [view.loaded, readOnly, view.draft, view.current],
  );
  const editing = useDraftEditing({
    upstream,
    dirty: unsaved,
    hold: held,
    editor,
  });
  const adopted = readOnly ? undefined : editing.base;
  const draft = adopted ? adopted.draft : view.draft;
  const colleagues = useDraftPresence(
    view.loaded && !readOnly ? openTriggers : undefined,
    view.draft?.id,
  );
  useLayoutEffect(() => {
    if (readOnly) return;
    editor.current = {
      contents: (base) => ({
        ...base,
        triggers: localRef.current
          ? withSavedNames(localRef.current)
          : base.triggers,
      }),
      show: (contents, base) => {
        const next = sameDefinition(contents.triggers, base.triggers)
          ? undefined
          : contents.triggers;
        localRef.current = next;
        setLocal(next);
      },
      save: async () => {
        await save();
      },
    };
    return () => {
      editor.current = null;
    };
  });

  // Save the edits, merged with what others saved since.
  async function save(): Promise<boolean> {
    if (saving) return false;
    setSaving(true);
    setNotice("");
    try {
      const outcome = await editing.save((base) => ({
        ...base,
        triggers: localRef.current
          ? withSavedNames(localRef.current)
          : base.triggers,
      }));
      if ("saved" in outcome) {
        localRef.current = undefined;
        setLocal(undefined);
        setNotice(
          outcome.merged
            ? `${outcome.merged} ${text.draftSaved}`
            : text.draftSaved,
        );
        return true;
      }
      if ("failed" in outcome) setNotice(outcome.failed);
      return false;
    } finally {
      setSaving(false);
    }
  }

  function go(next: {
    version?: VersionParam | "current";
    changes?: boolean;
  }): Promise<void> {
    const target =
      next.version === undefined
        ? version
        : next.version === "current"
          ? undefined
          : next.version;
    return navigate({
      to: "/hook-triggers",
      search: {
        ...(endpoint ? { endpoint } : {}),
        ...versionSearch(target),
        ...((next.changes ?? changes) ? { changes: true } : {}),
      },
    });
  }

  // A draft that no longer exists leaves the page on the current version.
  useEffect(() => {
    if (view.redirect)
      void navigate({
        to: "/hook-triggers",
        search: {
          ...(endpoint ? { endpoint } : {}),
          ...(changes ? { changes: true } : {}),
        },
        replace: true,
        ignoreBlocker: true,
      });
  }, [view.redirect, endpoint, changes, navigate]);

  if (!view.loaded)
    return view.error ? (
      <Note error>{view.error}</Note>
    ) : (
      <Note>{text.reading}</Note>
    );
  const current = (adopted?.definitions ?? draft?.definitions ?? view.shown)!;
  const listed = readOnly ? view.shown?.triggers : (local ?? current.triggers);
  const opened =
    listed && Object.hasOwn(listed, active) ? listed[active] : undefined;

  const publishedSchedule = view.published?.triggers[active];
  const bar = (
    <>
      <DefinitionsBar
        view={{ ...view, draft }}
        setVersion={(next) => void go({ version: next ?? "current" })}
        changes={changes}
        setChanges={(open) => void go({ changes: open })}
        unsaved={unsaved}
        reset={() => {
          setLocal(undefined);
          setNotice("");
          setGeneration((n) => n + 1);
          editing.restart();
        }}
        colleagues={readOnly ? [] : colleagues}
        conflicts={
          readOnly || editing.conflicts.length === 0
            ? undefined
            : {
                count: editing.conflicts.length,
                who: conflictAuthor(editing.conflicts, editing.me),
                open: editing.openPanel,
              }
        }
        crumbs={
          changes
            ? [{ key: "compare", label: text.compare }]
            : opened
              ? [
                  {
                    key: "endpoints",
                    label: text.endpointsCrumb,
                    onClick: () => setActive(""),
                  },
                  { key: "endpoint", label: opened.name || active },
                ]
              : []
        }
        back={changes ? () => void go({ changes: false }) : undefined}
      />
      {!changes &&
        (opened ? (
          <DefinitionsTabBar />
        ) : (
          <DefinitionsTabs
            tab="endpoints"
            version={version}
            view={view}
            shown={readOnly ? view.shown : current}
          />
        ))}
    </>
  );
  if (changes)
    return (
      <>
        {bar}
        <DefinitionsChanges view={view} />
      </>
    );
  if (view.shown === undefined)
    return (
      <>
        {bar}
        {view.error ? (
          <Note error>{view.error}</Note>
        ) : (
          <Note>{text.reading}</Note>
        )}
      </>
    );
  const hooks = readOnly
    ? view.shown.triggers
    : (local ?? current.triggers);
  const dirty = !readOnly && local !== undefined;
  const shownNumber =
    typeof view.choice === "number" ? view.choice : view.version?.version;

  return (
    <>
      {bar}
      <ConflictPanel editing={editing} />
      {!readOnly && editing.notice && (
        <div className="ht-update" role="status">
          <p>{editing.notice}</p>
          <IconButton label={text.dismiss} onClick={editing.dismiss}>
            <Close size={16} />
          </IconButton>
        </div>
      )}
      {view.choice === "current" &&
        opened?.source === "schedule" &&
        before.triggers[active]?.source === "schedule" &&
        can("schedules.get") === true && (
          <ScheduleOperations
            key={active}
            endpoint={active}
            names={Object.keys(before.triggers[active].triggers).sort()}
          />
        )}
      <TriggerEndpointsEditor
        key={`${generation}:${JSON.stringify(version ?? "current")}:${endpoint}`}
        active={active}
        setActive={setActive}
        hooks={hooks}
        dirty={dirty}
        notice={notice}
        saving={saving}
        readOnly={
          readOnly
            ? view.choice === "draft"
              ? text.noEditPermission
              : text.readOnlyState(shownNumber)
            : undefined
        }
        reportUnsaved={setUnsaved}
        reportHeld={setHeld}
        change={setLocal}
        hasDraft={!!draft}
        published={(id) =>
          !view.published || Object.hasOwn(view.published.triggers, id)
        }
        editors={readOnly ? [] : showing(colleagues, openTriggers)}
        save={save}
        cancel={() => setLocal(undefined)}
      />
    </>
  );
}

// `readOnly` says why the definitions shown cannot be edited; `reportUnsaved`
// follows edits that are not saved in the draft yet, including invalid YAML.
export function TriggerEndpointsEditor({
  initialEndpoint = "",
  active: shownEndpoint,
  setActive: showEndpoint,
  hooks,
  dirty,
  notice,
  saving,
  hasDraft,
  published = () => false,
  readOnly,
  reportUnsaved,
  reportHeld,
  lastChanges,
  editors = [],
  save,
  change,
  cancel,
}: {
  initialEndpoint?: string;
  // The endpoint open, when the page follows it; empty for the list.
  active?: string;
  setActive?: (id: string) => void;
  hooks: TriggerDefinitions;
  dirty: boolean;
  notice: string;
  saving: boolean;
  hasDraft: boolean;
  // The definition was published: its ID can no longer change.
  published?: (id: string) => boolean;
  readOnly?: string;
  reportUnsaved?: (unsaved: boolean) => void;
  // YAML waits for correction.
  reportHeld?: (held: boolean) => void;
  // The version that last changed each published definition.
  lastChanges?: Map<string, DefinitionsVersionSummary>;
  // Other identities that have the Triggers page open.
  editors?: string[];
  // Resolves true once the edits are saved.
  save: () => Promise<boolean>;
  change: (hooks: TriggerDefinitions) => void;
  cancel: () => void;
}) {
  const [ownActive, setOwnActive] = useState(initialEndpoint);
  const active = shownEndpoint ?? ownActive;
  const setActive = showEndpoint ?? setOwnActive;
  const text = useMessages(messages);
  const [query, setQuery] = useState("");
  const heading = useRef<HTMLHeadingElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const returning = useRef(false);
  const [pending, setPending] = useState("");
  const [yamlOpen, setYamlOpen] = useState(false);
  const [sourceBuffers, setSourceBuffers] = useState<
    Record<string, YamlBuffer>
  >({});
  const sourceBuffer = Object.hasOwn(sourceBuffers, active)
    ? sourceBuffers[active]
    : undefined;
  const sourceDirty = Object.keys(sourceBuffers).length > 0;
  const locked = !!readOnly || sourceDirty || saving;
  // Unfolded triggers, as <endpoint>/<trigger>.
  const [openTriggers, setOpenTriggers] = useState<Set<string>>(new Set());
  const hook = Object.hasOwn(hooks, active) ? hooks[active] : undefined;
  const inDetails = hook !== undefined;

  useEffect(() => {
    if (inDetails) heading.current?.focus();
    else if (returning.current) {
      search.current?.focus();
      returning.current = false;
    }
  }, [inDetails]);

  const leaveGuard = useLeaveGuard(dirty || sourceDirty, save, () =>
    setSourceBuffers({}),
  );
  useEffect(() => {
    reportUnsaved?.(dirty || sourceDirty);
  }, [dirty, sourceDirty, reportUnsaved]);
  useEffect(() => () => reportUnsaved?.(false), [reportUnsaved]);
  useEffect(() => reportHeld?.(sourceDirty), [sourceDirty, reportHeld]);
  useEffect(() => () => reportHeld?.(false), [reportHeld]);
  const lastChange = lastChanges?.get(active);
  const state = readOnly
    ? readOnly
    : dirty || sourceDirty
      ? text.unsavedChanges
      : hasDraft
        ? text.draftSavedState
        : text.publishedState;
  function drop(): void {
    cancel();
    setSourceBuffers({});
    setYamlOpen(false);
  }
  // The tab bar saves or cancels these edits and shows the YAML.
  const scoped = useEditorActions({
    dirty: !readOnly && (dirty || sourceDirty),
    saving,
    blocked: sourceDirty ? text.invalidYaml : undefined,
    state: !readOnly && (dirty || sourceDirty) ? state : undefined,
    editable: !readOnly,
    save: () => {
      if (!readOnly) void save();
    },
    cancel: () => {
      if (!readOnly) drop();
    },
    yaml: { shown: yamlOpen, available: true, show: setYamlOpen },
  });

  const filtered = Object.entries(hooks).filter(([id, item]) =>
    [id, item.name ?? "", item.path, ...Object.keys(item.triggers)].some(
      (value) =>
        value
          .toLocaleLowerCase()
          .includes(query.trim().toLocaleLowerCase()),
    ),
  );

  function back(): void {
    returning.current = true;
    setActive("");
    setPending("");
  }
  function addEndpoint(): void {
    let id = "hook";
    let n = 1;
    while (Object.hasOwn(hooks, id)) id = `hook-${n++}`;
    change({
      ...hooks,
      [id]: { path: "", proof: { type: "none" }, triggers: {} },
    });
    setActive(id);
  }
  function update(next: EndpointSpec): void {
    change({ ...hooks, [active]: next });
  }

  return (
    <section className="ht" aria-label={text.triggers}>
      {leaveGuard}
      <ConfirmDialog
        open={pending !== "" && pending === active}
        title={text.removeTitle(hook?.name || active)}
        description={text.removeQuestion}
        confirmLabel={text.confirmRemoval}
        cancelLabel={text.keepEndpoint}
        tone="danger"
        onCancel={() => setPending("")}
        onConfirm={() => {
          const next = { ...hooks };
          delete next[active];
          change(next);
          back();
          setPending("");
        }}
      />
      <PageActions>
        {!readOnly && !hook && (
          <Button
            variant="quiet"
            type="button"
            disabled={sourceDirty || saving}
            onClick={addEndpoint}
          >
            <Plus size={16} /> {text.addEndpoint}
          </Button>
        )}
        {!scoped && <span className="ht-save-state">{state}</span>}
        {!scoped && (
          <Button
            variant="quiet"
            aria-pressed={yamlOpen}
            type="button"
            onClick={() => setYamlOpen(!yamlOpen)}
          >
            YAML
          </Button>
        )}
        {!readOnly && !scoped && (
          <>
            <Button
              variant="quiet"
              type="button"
              disabled={saving || (!dirty && !sourceDirty)}
              onClick={drop}
            >
              {text.cancel}
            </Button>
            <Button
              variant="primary"
              type="button"
              disabled={sourceDirty || !dirty || saving}
              onClick={() => void save()}
            >
              {text.save}
            </Button>
          </>
        )}
      </PageActions>
      {editors.length > 0 && (
        <p className="ht-people">{alsoEditingTriggers(editors)}</p>
      )}
      {notice && (
        <p className="ht-notice" role="status">
          {notice}
        </p>
      )}
      {sourceDirty && (
        <p role="alert">
          {text.invalidYaml}
          {Object.keys(sourceBuffers).map((id) => (
            <Button
              key={id}
              variant="quiet"
              onClick={() => {
                setActive(id);
                setYamlOpen(true);
              }}
            >
              {text.endpointYaml(id)}
            </Button>
          ))}
        </p>
      )}
      {yamlOpen || hook?.source ? (
        <section className="ht-yaml" aria-label={text.yamlTitle(active)}>
          <YamlSourceEditor
            key={active}
            filename={`${active || "hooks"}.yaml`}
            editable={!readOnly && !saving && (!sourceDirty || !!sourceBuffer)}
            initial={{
              text: triggerSelectionYAML(hooks, active),
              error: "",
            }}
            buffer={sourceBuffer}
            retain={(buffer) =>
              setSourceBuffers((current) => {
                const next = { ...current };
                if (buffer) next[active] = buffer;
                else delete next[active];
                return next;
              })
            }
            dirty={() => {}}
            apply={(text) => {
              const next = applyTriggerSource(hooks, active, text);
              if (active && next.active !== active && published(active))
                throw new Error(idFixedText());
              for (const id of Object.keys(next.hooks))
                if (
                  !Object.hasOwn(hooks, id) &&
                  !published(id) &&
                  !isNewId(id)
                )
                  throw new Error(`${id}: ${idProblem(id, false)}`);
              change(next.hooks);
              if (next.active !== active) setActive(next.active);
            }}
          />
        </section>
      ) : (
        <fieldset disabled={sourceDirty || saving} className="ht-fields">
          {!hook && (
            <>
              <FilterBar
                search={
                  <SearchField
                    inputRef={search}
                    label={text.searchEndpoints}
                    value={query}
                    onValueChange={setQuery}
                    placeholder={text.searchPlaceholder}
                  />
                }
              />
              <Table
                caption={text.caption}
                mobileMetadata={([, item]) => (
                  <>
                    <code>{item.path || text.notConfigured}</code>
                    <span>
                      {proofTypeName(item.proof.type, text)} ·{" "}
                      {text.triggerCount(Object.keys(item.triggers).length)}
                    </span>
                  </>
                )}
                rows={filtered}
                rowKey={([id]) => id}
                onRowActivate={([id]) => {
                  setActive(id);
                  setPending("");
                }}
                columns={[
                  {
                    key: "endpoint",
                    header: text.endpoint,
                    cell: ([id, item]) => (
                      <span className="ht-endpoint-title">
                        <button
                          type="button"
                          className="ht-endpoint"
                          aria-label={`${item.name || id} ${item.path}`}
                          onClick={() => {
                            setActive(id);
                            setPending("");
                          }}
                        >
                          {item.name || id}
                        </button>
                        {item.name && <DefinitionId id={id} />}
                      </span>
                    ),
                  },
                  {
                    key: "path",
                    secondary: true,
                    header: text.path,
                    cell: ([, item]) => (
                      <code>{item.path || text.notConfigured}</code>
                    ),
                  },
                  {
                    key: "verification",
                    secondary: true,
                    header: text.verification,
                    cell: ([, item]) =>
                      proofTypeName(item.proof.type, text),
                  },
                  {
                    key: "triggers",
                    secondary: true,
                    header: text.triggers,
                    cell: ([, item]) => Object.keys(item.triggers).length,
                  },
                  ...(lastChanges
                    ? [
                        {
                          key: "published",
                          secondary: true,
                          header: text.lastPublished,
                          cell: ([id]: [string, EndpointSpec]) => {
                            const change = lastChanges.get(id);
                            return change ? lastChangeText(change) : "—";
                          },
                        },
                      ]
                    : []),
                ]}
                empty={
                  Object.keys(hooks).length === 0
                    ? text.noTriggersYet
                    : text.noMatchingEndpoints
                }
              />
            </>
          )}
          {hook && (
            <div className="ht-editor">
              <div className="ht-detail-heading">
                {/* On a definitions page, the trail leads back to the list. */}
                {showEndpoint === undefined && (
                  <Button variant="outline" type="submit" onClick={back}>
                    {text.allEndpoints}
                  </Button>
                )}
                <div className="ht-detail-title">
                  <h3 ref={heading} tabIndex={-1}>
                    {hook.name || active}
                  </h3>
                  {hook.name && <DefinitionId id={active} />}
                </div>
                {lastChange && (
                  <span className="ht-version">
                    {lastChangeText(lastChange)}
                  </span>
                )}
                {!readOnly && (
                  <Menu
                    label={text.endpointActions}
                    className="ht-detail-menu"
                    items={[
                      {
                        key: "remove",
                        label: text.removeEndpoint,
                        danger: true,
                        disabled: locked,
                        onSelect: () => setPending(active),
                      },
                    ]}
                  />
                )}
              </div>
              {/* A read-only version keeps its navigation usable. */}
              <fieldset disabled={locked} className="ht-fields">
                <div className="ht-row">
                  <Text
                    label={text.name}
                    value={hook.name ?? ""}
                    set={(name) => update({ ...hook, name })}
                    hint={text.nameHint}
                    error={nameProblem(hook.name ?? "")}
                    width="medium"
                  />
                  {readOnly || published(active) ? (
                    <FixedValue label={text.endpointId} value={active} />
                  ) : (
                    <EndpointIdField
                      id={active}
                      taken={(id) =>
                        id !== active && Object.hasOwn(hooks, id)
                      }
                      rename={(id) => {
                        const next = { ...hooks };
                        delete next[active];
                        change({ ...next, [id]: hook });
                        setActive(id);
                      }}
                    />
                  )}
                  <Text
                    label={text.path}
                    value={hook.path}
                    set={(path) => update({ ...hook, path })}
                    hint={text.pathHint}
                    placeholder="/api/v1/hooks/provider"
                    width="long"
                  />
                  <Choice
                    label={text.requestVerification}
                    value={hook.proof.type}
                    options={["none", "token", "hmac", "identity"]}
                    optionLabel={(type) =>
                      proofTypeName(type as ProofType, text)
                    }
                    hint={
                      hook.proof.type === "none"
                        ? text.noVerificationHint
                        : text.requestVerificationHint
                    }
                    set={(type) =>
                      update({
                        ...hook,
                        proof: changeProofType(
                          hook.proof,
                          type as ProofType,
                        ),
                      })
                    }
                    width="medium"
                  />
                  {(hook.proof.type === "token" ||
                    hook.proof.type === "hmac") && (
                    <>
                      <Text
                        label={text.verificationHeader}
                        value={hook.proof.header ?? ""}
                        hint={
                          hook.proof.type === "token"
                            ? text.tokenHeaderHint
                            : text.signatureHeaderHint
                        }
                        set={(header) =>
                          update({
                            ...hook,
                            proof: { ...hook.proof, header },
                          })
                        }
                        width="medium"
                      />
                      <Text
                        label={text.secretName}
                        value={hook.proof.secret ?? ""}
                        hint={
                          hook.proof.type === "token"
                            ? text.tokenSecretHint
                            : text.signatureSecretHint
                        }
                        set={(secret) =>
                          update({
                            ...hook,
                            proof: { ...hook.proof, secret },
                          })
                        }
                        width="medium"
                      />
                    </>
                  )}
                  {hook.proof.type === "identity" && (
                    <Text
                      label={text.allowedRoles}
                      value={(hook.proof.roles ?? []).join(", ")}
                      hint={text.allowedRolesHint}
                      width="long"
                      set={(value) =>
                        update({
                          ...hook,
                          proof: {
                            ...hook.proof,
                            roles: value
                              .split(",")
                              .map((role) => role.trim())
                              .filter(Boolean),
                          },
                        })
                      }
                    />
                  )}
                  {hook.proof.type === "hmac" && (
                    <Text
                      label={text.signaturePrefix}
                      value={hook.proof.prefix ?? ""}
                      hint={text.signaturePrefixHint}
                      set={(prefix) =>
                        update({
                          ...hook,
                          proof: { ...hook.proof, prefix },
                        })
                      }
                      width="short"
                    />
                  )}
                </div>
              </fieldset>
              <div className="ht-triggers-head">
                <div>
                  <h3>{text.triggers}</h3>
                  <p>{text.triggersIntro}</p>
                </div>
                {!readOnly && (
                  <Button
                    variant="outline"
                    type="button"
                    disabled={locked}
                    onClick={() => {
                      let name = "trigger";
                      let n = 1;
                      while (Object.hasOwn(hook.triggers, name))
                        name = `trigger-${n++}`;
                      // The new trigger comes first and opens.
                      update({
                        ...hook,
                        triggers: {
                          [name]: { when: "", identifier: "" },
                          ...hook.triggers,
                        },
                      });
                      setOpenTriggers((current) =>
                        new Set(current).add(`${active}/${name}`),
                      );
                    }}
                  >
                    {text.addTrigger}
                  </Button>
                )}
              </div>
              {Object.entries(hook.triggers).map(([name, trigger]) => {
                const key = `${active}/${name}`;
                const write = (patch: Partial<typeof trigger>) =>
                  update({
                    ...hook,
                    triggers: {
                      ...hook.triggers,
                      [name]: { ...trigger, ...patch },
                    },
                  });
                const rename = (nextName: string) => {
                  if (!nextName || Object.hasOwn(hook.triggers, nextName))
                    return;
                  const next = { ...hook.triggers };
                  delete next[name];
                  update({
                    ...hook,
                    triggers: { ...next, [nextName]: trigger },
                  });
                  setOpenTriggers((current) => {
                    const open = new Set(current);
                    if (open.delete(key)) open.add(`${active}/${nextName}`);
                    return open;
                  });
                };
                return (
                  <div className="ht-trigger" key={name}>
                    <Disclosure
                      open={openTriggers.has(key)}
                      onOpenChange={(open) =>
                        setOpenTriggers((current) => {
                          const next = new Set(current);
                          if (open) next.add(key);
                          else next.delete(key);
                          return next;
                        })
                      }
                      title={
                        <span className="ht-trigger__title">
                          <strong>{name}</strong>
                          {trigger.description ? (
                            <span className="ht-trigger__summary">
                              {trigger.description}
                            </span>
                          ) : (
                            trigger.when && (
                              <code className="ht-trigger__summary">
                                {trigger.when}
                              </code>
                            )
                          )}
                        </span>
                      }
                      actions={
                        !readOnly && (
                          <Button
                            variant="outline"
                            type="button"
                            disabled={locked}
                            aria-label={text.removeTriggerNamed(name)}
                            onClick={() => {
                              const next = { ...hook.triggers };
                              delete next[name];
                              update({ ...hook, triggers: next });
                            }}
                          >
                            {text.remove}
                          </Button>
                        )
                      }
                    >
                      <fieldset disabled={locked} className="ht-fields">
                        <div className="ht-row">
                          <TriggerNameField
                            name={name}
                            rename={(next) => {
                              rename(next);
                              return (
                                !!next &&
                                !Object.hasOwn(hook.triggers, next)
                              );
                            }}
                          />
                          <Text
                            label={text.triggerDescription}
                            value={trigger.description ?? ""}
                            hint={text.triggerDescriptionHint(
                              [...(trigger.description ?? "")].length,
                            )}
                            error={
                              [...(trigger.description ?? "")].length >
                              maxDescriptionChars
                                ? text.triggerDescriptionTooLong
                                : undefined
                            }
                            set={(description) =>
                              write({
                                description: description || undefined,
                              })
                            }
                            width="long"
                          />
                        </div>
                        <div className="ht-code">
                          <TextArea
                            label={text.condition}
                            rows={2}
                            value={trigger.when}
                            hint={text.conditionHint}
                            set={(when) => write({ when })}
                          />
                          <TextArea
                            label={text.elementIdentifier}
                            rows={2}
                            value={trigger.identifier}
                            hint={text.elementIdentifierHint}
                            set={(identifier) => write({ identifier })}
                          />
                        </div>
                        <Disclosure
                          title={text.advancedOptions}
                          defaultOpen={
                            !!(
                              trigger.event ||
                              trigger.body ||
                              trigger.dedupKey
                            )
                          }
                        >
                          <Text
                            label={text.eventName}
                            value={trigger.event ?? ""}
                            hint={text.eventNameHint}
                            set={(event) =>
                              write({ event: event || undefined })
                            }
                            width="medium"
                          />
                          <div className="ht-code ht-code--pair">
                            <TextArea
                              label={text.bodyExpression}
                              rows={4}
                              value={trigger.body ?? ""}
                              hint={text.bodyExpressionHint}
                              set={(body) =>
                                write({ body: body || undefined })
                              }
                            />
                            <TextArea
                              label={text.deliveryKey}
                              rows={4}
                              value={trigger.dedupKey ?? ""}
                              hint={text.deliveryKeyHint}
                              set={(dedupKey) =>
                                write({ dedupKey: dedupKey || undefined })
                              }
                            />
                          </div>
                        </Disclosure>
                      </fieldset>
                    </Disclosure>
                  </div>
                );
              })}
              {!Object.keys(hook.triggers).length && (
                <p>{text.noTriggers}</p>
              )}
            </div>
          )}
        </fieldset>
      )}
    </section>
  );
}

// The ID of a definition never published. A valid, free ID renames the
// definition as it is typed; another stays in the field with the reason.
function EndpointIdField({
  id,
  taken,
  rename,
}: {
  id: string;
  taken: (id: string) => boolean;
  rename: (id: string) => void;
}): ReactElement {
  const text = useMessages(messages);
  const [typed, setTyped] = useState(id);
  // Another change of the ID, such as through YAML, replaces what was typed.
  const [shown, setShown] = useState(id);
  if (shown !== id) {
    setShown(id);
    setTyped(id);
  }
  const problem = idProblem(typed, taken(typed));
  return (
    <Text
      label={text.endpointId}
      value={typed}
      set={(next) => {
        setTyped(next);
        if (next !== id && idProblem(next, taken(next)) === undefined)
          rename(next);
      }}
      hint={text.idHint}
      error={problem}
      required
      width="medium"
    />
  );
}

type ProofType = EndpointSpec["proof"]["type"];

function proofTypeName(
  type: ProofType,
  text: (typeof messages)["en"],
): string {
  const names: Record<string, string> = {
    none: text.proofNone,
    token: text.proofToken,
    hmac: text.proofHmac,
    identity: text.proofIdentity,
  };
  return names[type] ?? type;
}

// A trigger's name, renamed when the field loses focus. `rename` says
// whether the rename succeeded; otherwise the original name is restored.
function TriggerNameField({
  name,
  rename,
}: {
  name: string;
  rename: (next: string) => boolean;
}): ReactElement {
  const text = useMessages(messages);
  const id = useId();
  return (
    <div className="ds-field">
      <label className="ds-field__label" htmlFor={id}>
        {text.triggerName}
      </label>
      <input
        id={id}
        defaultValue={name}
        spellCheck={false}
        aria-describedby={`${id}-hint`}
        onBlur={(event) => {
          if (!rename(event.target.value.trim())) event.target.value = name;
        }}
      />
      <span className="ds-field__hint" id={`${id}-hint`}>
        {text.triggerNameHint}
      </span>
    </div>
  );
}

const messages = defineMessages({
  en: {
    allEndpoints: "← All endpoints",
    endpointsCrumb: "Endpoints",
    compare: "Compare",
    endpointActions: "Endpoint actions",
    removeTitle: (name: string) => `Delete endpoint ${name}?`,
    expectedEndpoints:
      "Expected endpoint names with path, proof and triggers.",
    expectedEndpoint: "Expected an endpoint document.",
    missingId: "An endpoint document requires a nonempty id.",
    expectedFields: "Expected path, proof and triggers.",
    endpointExists: (id: string) => `Endpoint ${id} already exists.`,
    reading: "Reading the triggers…",
    draftSaved: "Draft saved.",
    triggers: "Triggers",
    unsavedChanges: "Unsaved changes",
    draftSavedState: "Draft saved",
    publishedState: "Published",
    cancel: "Cancel",
    save: "Save to draft",
    readOnlyState: (version?: number) =>
      `${
        version === undefined
          ? "Current published version"
          : `Version ${version}`
      } · read only`,
    noEditPermission: "You do not have permission to edit this draft.",
    invalidYaml: "Correct or discard the invalid YAML before editing the form.",
    endpointYaml: (id: string) => `${id || "All endpoints"} YAML`,
    searchEndpoints: "Search endpoints",
    searchPlaceholder: "Name, path or trigger",
    addEndpoint: "Add endpoint",
    caption: "Trigger endpoints",
    notConfigured: "Not configured",
    triggerCount: (count: number) => `${count} triggers`,
    endpoint: "Endpoint",
    path: "Path",
    verification: "Verification",
    noTriggersYet: "No triggers yet.",
    noMatchingEndpoints: "No matching endpoints.",
    removeEndpoint: "Remove endpoint",
    removeQuestion: "Remove this endpoint and all its triggers?",
    confirmRemoval: "Confirm removal",
    keepEndpoint: "Keep endpoint",
    intro:
      "An endpoint receives the requests an external tool sends to its address. Its triggers decide whether a request starts a run, and for which element; workflows subscribe to a trigger.",
    endpointId: "Endpoint ID",
    name: "Name",
    nameHint: "Shown instead of the identifier; at most 100 characters.",
    idHint:
      "Workflows subscribe through this identifier. Lowercase letters, digits and hyphens, starting with a letter; it cannot change after the first publication.",
    pathHint:
      "Address the external tool sends its requests to, under /api/v1/hooks/, for example /api/v1/hooks/board.",
    requestVerification: "Request verification",
    requestVerificationHint:
      "How ordos checks that a request comes from the expected tool.",
    noVerificationHint:
      "No check: every request sent to this address is accepted.",
    proofNone: "None",
    proofToken: "Token in a header",
    proofHmac: "HMAC signature of the body",
    proofIdentity: "Service account (IAM roles)",
    verificationHeader: "Verification header",
    tokenHeaderHint:
      "HTTP header holding the token, for example X-Gitlab-Token.",
    signatureHeaderHint:
      "HTTP header holding the signature, for example X-Hub-Signature-256.",
    secretName: "Secret name",
    tokenSecretHint: "Project secret holding the expected token.",
    signatureSecretHint: "Project secret holding the signing key.",
    allowedRoles: "Allowed roles",
    allowedRolesHint:
      "IAM roles separated by commas; the sender must hold at least one.",
    signaturePrefix: "Signature prefix",
    signaturePrefixHint:
      "Text before the signature in the header, for example sha256=. Leave empty when there is none.",
    triggersIntro:
      "Each trigger examines every request received, independently of the others. Expressions read body (the JSON body), headers (lowercase names) and path.",
    triggerName: "Trigger name",
    triggerNameHint:
      "Workflows subscribe to this name. Letters, digits and hyphens.",
    condition: "Condition",
    conditionHint:
      'The trigger fires only when this expression is true. Example: body.action == "opened"',
    elementIdentifier: "Element identifier",
    elementIdentifierHint:
      'The element the run works on, as type/id. Example: "ticket/" + body.issue.key',
    advancedOptions: "Advanced options",
    eventName: "Event name",
    eventNameHint:
      "Name of the event passed to the run. Used when the workflow gathers events into a queued run.",
    bodyExpression: "Body expression",
    bodyExpressionHint:
      "The part of the JSON body passed to the run, for example body.object_attributes. Empty: the whole body is passed.",
    deliveryKey: "Delivery key expression",
    deliveryKeyHint:
      "Delivery ID given by the sender, for example headers['x-delivery-id']. Requests with the same key start only one run. Empty: only identical requests are ignored.",
    remove: "Remove",
    removeTriggerNamed: (name: string) => `Remove trigger ${name}`,
    addTrigger: "Add trigger",
    triggerDescription: "Description",
    triggerDescriptionHint: (length: number) =>
      `What this trigger reacts to, shown when it is folded. ${length}/${maxDescriptionChars}`,
    triggerDescriptionTooLong: `At most ${maxDescriptionChars} characters.`,
    noTriggers: "No triggers configured.",
    yamlTitle: (active: string) => `YAML — ${active || "triggers"}`,
    lastPublished: "Last published",
    dismiss: "Dismiss this message",
  },
  fr: {
    allEndpoints: "← Tous les endpoints",
    endpointsCrumb: "Endpoints",
    compare: "Comparer",
    endpointActions: "Actions sur l'endpoint",
    removeTitle: (name) => `Supprimer l'endpoint ${name} ?`,
    expectedEndpoints:
      "Noms d'endpoints attendus, avec path, proof et triggers.",
    expectedEndpoint: "Document d'endpoint attendu.",
    missingId: "Un document d'endpoint nécessite un id non vide.",
    expectedFields: "Champs path, proof et triggers attendus.",
    endpointExists: (id) => `L'endpoint ${id} existe déjà.`,
    reading: "Lecture des déclencheurs…",
    draftSaved: "Brouillon enregistré.",
    triggers: "Déclencheurs",
    unsavedChanges: "Modifications non enregistrées",
    draftSavedState: "Brouillon enregistré",
    publishedState: "Publié",
    cancel: "Annuler",
    save: "Enregistrer dans le brouillon",
    readOnlyState: (version) =>
      `${
        version === undefined
          ? "Version publiée actuelle"
          : `Version ${version}`
      } · lecture seule`,
    noEditPermission: "Vous ne pouvez pas modifier ce brouillon.",
    invalidYaml:
      "Corrigez ou abandonnez le YAML invalide avant de modifier le formulaire.",
    endpointYaml: (id) => `YAML de ${id || "tous les endpoints"}`,
    searchEndpoints: "Rechercher des endpoints",
    searchPlaceholder: "Nom, chemin ou déclencheur",
    addEndpoint: "Ajouter un endpoint",
    caption: "Endpoints de déclenchement",
    notConfigured: "Non configuré",
    triggerCount: (count) =>
      count <= 1 ? `${count} déclencheur` : `${count} déclencheurs`,
    endpoint: "Endpoint",
    path: "Chemin",
    verification: "Vérification",
    noTriggersYet: "Aucun déclencheur pour l'instant.",
    noMatchingEndpoints: "Aucun endpoint correspondant.",
    removeEndpoint: "Supprimer l'endpoint",
    removeQuestion: "Supprimer cet endpoint et tous ses déclencheurs ?",
    confirmRemoval: "Confirmer la suppression",
    keepEndpoint: "Conserver l'endpoint",
    intro:
      "Un endpoint reçoit les requêtes qu'un outil externe envoie à son adresse. Ses déclencheurs décident si une requête démarre un run, et pour quel élément ; les workflows s'abonnent à un déclencheur.",
    endpointId: "Identifiant de l'endpoint",
    name: "Nom",
    nameHint:
      "Affiché à la place de l'identifiant ; 100 caractères au plus.",
    idHint:
      "Les workflows s'abonnent par cet identifiant. Lettres minuscules, chiffres et tirets, en commençant par une lettre ; il ne change plus après la première publication.",
    pathHint:
      "Adresse où l'outil externe envoie ses requêtes, sous /api/v1/hooks/, par exemple /api/v1/hooks/board.",
    requestVerification: "Vérification des requêtes",
    requestVerificationHint:
      "Comment ordos vérifie qu'une requête vient bien de l'outil attendu.",
    noVerificationHint:
      "Aucune vérification : toute requête envoyée à cette adresse est acceptée.",
    proofNone: "Aucune",
    proofToken: "Jeton dans un en-tête",
    proofHmac: "Signature HMAC du corps",
    proofIdentity: "Compte de service (rôles IAM)",
    verificationHeader: "En-tête de vérification",
    tokenHeaderHint:
      "En-tête HTTP qui porte le jeton, par exemple X-Gitlab-Token.",
    signatureHeaderHint:
      "En-tête HTTP qui porte la signature, par exemple X-Hub-Signature-256.",
    secretName: "Nom du secret",
    tokenSecretHint: "Secret d'ordos qui contient le jeton attendu.",
    signatureSecretHint:
      "Secret d'ordos qui contient la clé de signature.",
    allowedRoles: "Rôles autorisés",
    allowedRolesHint:
      "Rôles IAM séparés par des virgules ; l'expéditeur doit en avoir au moins un.",
    signaturePrefix: "Préfixe de signature",
    signaturePrefixHint:
      "Texte placé avant la signature dans l'en-tête, par exemple sha256=. Laissez vide s'il n'y en a pas.",
    triggersIntro:
      "Chaque déclencheur examine toutes les requêtes reçues, indépendamment des autres. Les expressions lisent body (le corps JSON), headers (noms en minuscules) et path.",
    triggerName: "Nom du déclencheur",
    triggerNameHint:
      "Les workflows s'abonnent à ce nom. Lettres, chiffres et tirets.",
    condition: "Condition",
    conditionHint:
      'Le déclencheur réagit seulement si cette expression est vraie. Exemple : body.action == "opened"',
    elementIdentifier: "Identifiant de l'élément",
    elementIdentifierHint:
      'Élément sur lequel le run travaille, sous la forme type/identifiant. Exemple : "ticket/" + body.issue.key',
    advancedOptions: "Options avancées",
    eventName: "Nom de l'événement",
    eventNameHint:
      "Nom de l'événement transmis au run. Il sert quand le workflow regroupe les événements dans un run en attente.",
    bodyExpression: "Expression du corps",
    bodyExpressionHint:
      "Partie du corps JSON transmise au run, par exemple body.object_attributes. Vide : tout le corps est transmis.",
    deliveryKey: "Expression de la clé de livraison",
    deliveryKeyHint:
      "Identifiant de livraison donné par l'expéditeur, par exemple headers['x-delivery-id']. Les requêtes avec la même clé ne démarrent qu'un run. Vide : seules les requêtes identiques sont ignorées.",
    remove: "Supprimer",
    removeTriggerNamed: (name) => `Supprimer le déclencheur ${name}`,
    addTrigger: "Ajouter un déclencheur",
    triggerDescription: "Description",
    triggerDescriptionHint: (length) =>
      `Ce à quoi réagit ce déclencheur, affiché quand il est replié. ${length}/${maxDescriptionChars}`,
    triggerDescriptionTooLong: `${maxDescriptionChars} caractères au plus.`,
    noTriggers: "Aucun déclencheur configuré.",
    yamlTitle: (active) => `YAML — ${active || "déclencheurs"}`,
    lastPublished: "Dernière publication",
    dismiss: "Masquer ce message",
  },
});
