import "./definitions-bar.css";
import { useId, useRef, useState } from "react";
import { useLocation, useNavigate, useRouter } from "@tanstack/react-router";
import { createPortal } from "react-dom";
import type { ReactElement } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import {
  ConfirmDialog,
  Dialog,
} from "../../../design-system/src/components/Dialog";
import { IconButton } from "../../../design-system/src/components/IconButton";
import {
  Check,
  ChevronLeft,
  Close,
  Download,
  Plus,
  Refresh,
  Upload,
} from "../../../design-system/src/components/icons";
import { Avatar } from "../../../design-system/src/components/Avatar";
import { Menu } from "../../../design-system/src/components/Menu";
import { useMediaQuery } from "../../../design-system/src/components/popover-hooks";
import { Status } from "../../../design-system/src/components/Status";
import type { StatusTone } from "../../../design-system/src/components/Status";
import { Notice } from "../../../design-system/src/components/states";
import {
  checkDraft,
  definitions as readPublished,
  definitionsVersion,
  definitionsVersions,
  discardDraft,
  getDraft,
  publishDraft,
} from "../api/api";
import type {
  Definitions,
  DefinitionsDraft,
  DefinitionsVersionSummary,
  DraftCheck,
} from "../api/api";
import {
  draftErrorMessage,
  errorMessage,
  refusedRevision,
} from "../api/errors";
import type { DraftRevision } from "../api/errors";
import { formatDateTime, formatWhen } from "../format";
import { useIdentityId, useAllowed } from "../shell/permissions";
import { changeCount, definitionChanges } from "./definitions-draft";
import { colleagueText } from "./definitions-presence";
import type { Colleague } from "./definitions-presence";
import { refreshPublished, revisionKey } from "./definitions-sync";
import type {
  Change,
  DefinitionChanges,
  DefinitionKind,
} from "./definitions-draft";
import {
  checkMetadata,
  draftBehind,
  maxMetadataEntries,
  metadataProblemText,
  versionSearch,
} from "./definitions-versions";
import { DraftDialog, draftLabel, useDraftUpdate } from "./definitions-drafts";
import { DefinitionsPicker } from "./definitions-picker";
import { TrialDialog } from "./trial-dialog";
import { ConflictPanel } from "./definitions-conflicts";
import { ProjectChanges } from "./definitions-project-changes";
import { AffectedPaths } from "./definitions-affected";
import { RoleChanges } from "./definitions-role-changes";
import { AssetChanges } from "./definitions-asset-changes";
import type {
  DefinitionsView,
  MetadataRow,
  VersionParam,
} from "./definitions-versions";
import { ArchiveImport } from "./archive-import";
import { useRegisteredEditor, useSectionNotice } from "./definitions-actions";
import { FrameActions, useTrailItems } from "../shell/actions";
import type { TrailItem } from "../shell/actions";
import { assetsTarget, exportUrl } from "./definitions-tabs";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

// The server's limit on a version's short name, in characters.
const maxVersionName = 24;

const tones: Record<Change, StatusTone> = {
  added: "success",
  modified: "waiting",
  removed: "failure",
};

// The state of one definition compared with an earlier version.
export function ChangeBadge({
  change,
  kind = "workflows",
}: {
  change: Change;
  kind?: DefinitionKind;
}): ReactElement {
  const text = useMessages(messages);
  return (
    <Status tone={tones[change]} filled icon={false}>
      {text.change(change, kind)}
    </Status>
  );
}

// Every workflow and trigger definition the draft adds, modifies or deletes.
export function ChangeList({
  changes,
}: {
  changes: DefinitionChanges;
}): ReactElement {
  const text = useMessages(messages);
  if (changeCount(changes) === 0)
    return <p className="draft-changes__empty">{text.noChanges}</p>;
  return (
    <div className="draft-changes">
      {(["workflows", "triggers"] as const).map((kind) =>
        (["added", "modified", "removed"] as const).some(
          (change) => changes[kind][change].length > 0,
        ) ? (
          <section key={kind} className="draft-changes__group">
            <h3>{text.kind(kind)}</h3>
            {(["added", "modified", "removed"] as const).map(
              (change) =>
                changes[kind][change].length > 0 && (
                  <div key={change} className="draft-changes__row">
                    <Status tone={tones[change]} filled icon={false}>
                      {text.group(change, kind)}
                    </Status>
                    <ul aria-label={text.groupLabel(change, kind)}>
                      {changes[kind][change].map((name) => (
                        <li key={name}>{name}</li>
                      ))}
                    </ul>
                  </div>
                ),
            )}
          </section>
        ) : null,
      )}
    </div>
  );
}

// Who published a version, when, and the metadata given with it.
export function VersionFacts({
  version,
}: {
  version: DefinitionsVersionSummary;
}): ReactElement {
  const text = useMessages(messages);
  const [all, setAll] = useState(false);
  const entries = Object.entries(version.metadata ?? {}).sort(([a], [b]) =>
    a < b ? -1 : a > b ? 1 : 0,
  );
  const folded = entries.length > 4 && !all;
  return (
    <div className="version-facts">
      <span className="version-facts__published">
        {version.author === "migration"
          ? text.recorded(formatDateTime(version.publishedAt))
          : text.publishedBy(
              formatDateTime(version.publishedAt),
              version.author,
            )}
      </span>
      {entries.length > 0 && (
        <dl
          className="version-facts__metadata"
          aria-label={text.metadataOf(version.version)}
        >
          {(folded ? entries.slice(0, 3) : entries).map(([key, value]) => (
            <div key={key}>
              <dt>{key}</dt>
              <dd>{value}</dd>
            </div>
          ))}
        </dl>
      )}
      {entries.length > 4 && (
        <Button
          variant="quiet"
          className="version-facts__more"
          aria-expanded={!folded}
          onClick={() => setAll(!all)}
        >
          {folded ? text.allMetadata(entries.length) : text.lessMetadata}
        </Button>
      )}
    </div>
  );
}

// What the publication confirmation read: the draft as it will be published.
type PublicationCheck =
  | { reading: true }
  | { failed: string }
  | {
      draft?: DefinitionsDraft;
      published: Definitions;
      version?: DefinitionsVersionSummary;
      // The version the draft started from, when it is not the current one.
      base?: Definitions;
      // What the publication affects; undefined when the reader may not ask.
      checks?: DraftCheck;
      // The draft revision shown before this read.
      since: string;
    };

// Navigation, draft actions and publication confirmation for definitions pages.
export function DefinitionsBar({
  view,
  setVersion,
  changes: comparing,
  setChanges,
  unsaved,
  reset,
  colleagues = [],
  conflicts,
  crumbs = [],
  back,
}: {
  view: DefinitionsView;
  setVersion: (version: VersionParam | undefined) => void;
  changes: boolean;
  setChanges: (open: boolean) => void;
  unsaved: boolean;
  reset: () => void;
  colleagues?: Colleague[];
  conflicts?: { count: number; who: string; open: () => void };
  crumbs?: TrailItem[];
  back?: () => void;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed();
  const me = useIdentityId();
  const queryClient = useQueryClient();
  const metadataId = useId();
  const [dialog, setDialog] = useState<
    "publish" | "discard" | "reload" | "create" | "try"
  >();
  // The version a new draft starts from, the current one when undefined.
  const [startFrom, setStartFrom] = useState<number>();
  const [asIs, setAsIs] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const [notice, setNotice] = useSectionNotice();
  const [rows, setRows] = useState<MetadataRow[]>([]);
  const [versionName, setVersionName] = useState("");
  const [checked, setChecked] = useState(false);
  const [check, setCheck] = useState<PublicationCheck>();
  const publicationRead = useRef(0);
  // The publication refusal can be followed by reading the draft again.
  const [stale, setStale] = useState(false);
  const rowList = useRef<HTMLDivElement>(null);
  const importer = useRef<(() => void) | null>(null);
  // On a phone, comparing and deleting the draft join the other actions in
  // the menu.
  const narrow = useMediaQuery("(max-width: 640px)");
  const navigate = useNavigate();
  const router = useRouter();
  const goBack =
    back ??
    crumbs
      .slice(0, -1)
      .reverse()
      .find((one) => one.onClick)?.onClick;
  const [trailSlot, setTrailSlot] = useState<HTMLElement | null>(null);
  const { draft, choice } = view;
  const editor = useRegisteredEditor();
  // Edits on the page that are not in the draft yet.
  const pending = unsaved || !!editor?.dirty;
  const metadata = checkMetadata(rows);
  const metadataInvalid =
    metadata.tooMany ||
    metadata.problems.some((found) => found.key || found.value);

  const editingDraft = choice === "draft" && draft !== undefined;
  // The published version shown, by number when the page knows it.
  const shownNumber =
    typeof choice === "number" ? choice : view.version?.version;
  const canCreate = !!can("create-definitions-draft");
  const shownParam: VersionParam | undefined = editingDraft
    ? { draft: draft.id }
    : typeof choice === "number"
      ? choice
      : undefined;
  useTrailItems(
    [
      {
        key: "definitions",
        label: text.definitions,
        onClick: () =>
          void navigate({
            to: "/workflows",
            search: { workflow: "", ...versionSearch(shownParam) },
          }),
      },
      {
        key: "shown",
        control: true,
        label: <span className="definitions-trail-slot" ref={setTrailSlot} />,
      },
      ...crumbs,
    ],
    [
      JSON.stringify(shownParam),
      crumbs.map((one) => `${one.key}:${String(one.label)}`).join("|"),
    ],
  );
  const behind = editingDraft && draftBehind(draft, view.current);
  const updating = useDraftUpdate(draft, view.current, me, () => {
    setNotice(text.updated(view.current?.version));
    reset();
  });
  const canCompare =
    !comparing &&
    ((editingDraft &&
      (!draft.baseVersion || !!can("read-definitions-version"))) ||
      (shownNumber !== undefined && !!can("read-definitions-version")));

  function open(next: typeof dialog): void {
    setFailure("");
    setNotice("");
    if (next === "publish") {
      setRows([]);
      setVersionName("");
      setChecked(false);
      setAsIs(false);
      void readPublication(revisionKey(draft));
    }
    setDialog(next);
  }

  // Start a draft from `version`, the current one when undefined.
  function create(version?: number): void {
    setStartFrom(version);
    open("create");
  }

  // Review the saved draft against the latest publication.
  async function readPublication(since: string): Promise<void> {
    // Closing and reopening the dialog can leave an older validation in flight.
    const request = ++publicationRead.current;
    setCheck({ reading: true });
    setStale(false);
    setFailure("");
    setAsIs(false);
    const [current, publishedNow, versions] = await Promise.all([
      draft
        ? getDraft(draft.id)
        : Promise.resolve({ ok: true as const, value: undefined }),
      readPublished(),
      can("list-definitions-versions")
        ? definitionsVersions({ limit: 1 })
        : undefined,
    ]);
    if (request !== publicationRead.current) return;
    if (!current.ok) {
      setCheck({ failed: errorMessage(current.error) });
      return;
    }
    if (!publishedNow.ok) {
      setCheck({ failed: errorMessage(publishedNow.error) });
      return;
    }
    queryClient.setQueryData(["definitions"], publishedNow);
    // A draft that left was published or deleted: the page follows.
    if (!current.value) await refreshPublished(queryClient);
    if (draft) queryClient.setQueryData(["draft", draft.id], current);
    const latest = versions?.ok ? versions.value.items[0] : undefined;
    // What the versions published since the draft's start changed.
    let base: Definitions | undefined;
    const start = current.value?.baseVersion;
    if (latest && start && start !== latest.version) {
      const read = await definitionsVersion(start);
      if (request !== publicationRead.current) return;
      if (read.ok) base = read.value;
    }
    // After the draft is read: publication refuses a draft saved since.
    let checks: DraftCheck | undefined;
    if (current.value && can("validate-definitions-draft")) {
      const answer = await checkDraft(current.value.id);
      if (request !== publicationRead.current) return;
      if (!answer.ok) {
        setCheck({ failed: draftErrorMessage(answer.error, me) });
        return;
      }
      checks = answer.value;
    }
    setCheck({
      draft: current.value,
      published: publishedNow.value,
      version: latest,
      base,
      checks,
      since,
    });
  }

  // Who changed the draft since it was shown, and when.
  function changedSince(change: DraftRevision): string {
    const when = change.savedAt ? formatWhen(change.savedAt) : "";
    return change.author !== undefined && change.author === me
      ? text.changedInOtherTab(when)
      : text.changedSince(change.author, when);
  }

  async function publish(): Promise<void> {
    if (!check || !("published" in check) || !check.draft || busy) return;
    const target = check.draft;
    const late = draftBehind(target, check.version);
    if (late && !asIs) return;
    setChecked(true);
    if (metadataInvalid) {
      // Each row holds its key input, then its value input.
      const row = metadata.problems.findIndex(
        (found) => found.key || found.value,
      );
      if (row >= 0)
        rowList.current
          ?.querySelectorAll("input")
          [row * 2 + (metadata.problems[row].key ? 0 : 1)]?.focus();
      return;
    }
    setBusy(true);
    setFailure("");
    try {
      const done = await publishDraft(
        target,
        metadata.metadata,
        late && asIs,
        versionName.trim(),
      );
      if (!done.ok) {
        const change = refusedRevision(done.error);
        if (change || done.error.code === "NOT_FOUND") {
          setFailure(change ? changedSince(change) : text.draftGone);
          setStale(true);
        } else if (done.error.code === "CONFLICT") {
          setFailure(text.behindNow);
          setStale(true);
        } else setFailure(draftErrorMessage(done.error, me));
        return;
      }
      await queryClient.invalidateQueries();
      setDialog(undefined);
      setNotice(text.published);
      reset();
      setVersion(undefined);
    } finally {
      setBusy(false);
    }
  }

  async function discard(): Promise<void> {
    if (busy) return;
    setBusy(true);
    setFailure("");
    try {
      if (draft) {
        const removed = await discardDraft(draft);
        if (!removed.ok && removed.error.code !== "NOT_FOUND")
          throw new Error(draftErrorMessage(removed.error, me));
        queryClient.removeQueries({ queryKey: ["draft", draft.id] });
      }
      await queryClient.invalidateQueries({ queryKey: ["drafts"] });
      setNotice(text.discarded);
      reset();
      setVersion(undefined);
    } catch (error) {
      setFailure(error instanceof Error ? error.message : text.discardFailed);
    } finally {
      setBusy(false);
      setDialog(undefined);
    }
  }

  async function reload(): Promise<void> {
    setDialog(undefined);
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["draft"] }),
      queryClient.invalidateQueries({ queryKey: ["drafts"] }),
      queryClient.invalidateQueries({ queryKey: ["definitions"] }),
      queryClient.invalidateQueries({ queryKey: ["definitions-versions"] }),
      queryClient.invalidateQueries({ queryKey: ["files"] }),
    ]);
    reset();
  }

  const checkedDraft =
    check !== undefined && "published" in check ? check.draft : undefined;
  // The draft to publish started from an earlier version than the current.
  const lateCheck =
    check !== undefined &&
    "published" in check &&
    checkedDraft !== undefined &&
    draftBehind(checkedDraft, check.version);
  // The publisher may not change one of the paths or roles.
  const refused =
    check !== undefined &&
    "published" in check &&
    check.checks !== undefined &&
    (check.checks.affected.some((one) => one.refused) ||
      check.checks.roleChanges.some((one) => one.refused !== undefined));
  // The pack of the definitions shown, with their assets.
  const exported =
    (editingDraft
      ? can("read-definitions-draft")
      : can("read-definitions-version")) && view.shown !== undefined
      ? assetsTarget(view)
      : undefined;
  const canImport =
    !!can("save-definitions-draft") && (editingDraft || canCreate);
  const publishReason = !can(
    "publish-definitions-draft",
    "read-published-definitions",
  )
    ? text.noPublishRight
    : !editingDraft
      ? text.noDraft
      : pending
        ? text.saveFirst
        : undefined;
  const tryReason = !can("start-trial")
    ? text.noTryRight
    : !editingDraft
      ? text.noDraftToTry
      : pending
        ? text.saveFirstTry
        : undefined;
  const { workflow } = useLocation().search;
  const updateReason = pending
    ? text.saveFirstUpdate
    : !can("rebase-definitions-draft")
      ? text.noEditRight
      : undefined;
  // The page's edits, which the bar saves or cancels.
  const saveState =
    editingDraft && (pending || editor?.editable) ? (
      pending ? (
        <>
          <span
            className="definitions-section__unsaved"
            title={text.unsavedShort}
          >
            <span className="definitions-section__text">
              {text.unsavedShort}
            </span>
          </span>
          {editor?.editable && (
            <>
              <Button
                variant="outline"
                disabled={editor.saving}
                onClick={() => editor.cancel()}
              >
                {text.cancel}
              </Button>
              <Button
                variant="primary"
                disabled={view.missingDraft || editor.saving || !!editor.blocked}
                title={editor.blocked}
                onClick={() => editor.save()}
              >
                {editor.saving ? text.saving : text.save}
              </Button>
            </>
          )}
        </>
      ) : (
        <span className="definitions-section__saved" title={text.saved}>
          <Check size={14} />
          <span className="definitions-section__text">{text.saved}</span>
        </span>
      )
    ) : null;
  const exportPack = () => {
    if (!exported) return;
    const link = document.createElement("a");
    link.href = exportUrl(exported);
    link.download = "";
    link.click();
  };
  const notices =
    (view.readOnly && shownNumber !== undefined && view.loaded) ||
    (behind && view.current !== undefined) ||
    !!updating.failure ||
    (!!conflicts && conflicts.count > 0) ||
    (!!failure && dialog === undefined) ||
    !!notice;
  return (
    <>
      {view.missingDraft && <p role="alert">{text.copyEdits}</p>}
      {trailSlot &&
        createPortal(
          <DefinitionsPicker
            view={view}
            choose={(next) => {
              setNotice("");
              setFailure("");
              setVersion(next);
            }}
            create={canCreate ? create : undefined}
          />,
          trailSlot,
        )}
      <FrameActions>
        <div className="definitions-section" aria-label={text.bar}>
          <div className="definitions-section__start">
            {goBack && (
              <Button
                variant="quiet"
                aria-label={text.back}
                title={text.back}
                onClick={goBack}
              >
                <ChevronLeft size={16} />
                <span className="definitions-section__text">{text.back}</span>
              </Button>
            )}
            <Button
              variant="quiet"
              disabled={!canCreate || busy}
              aria-label={text.newDraft}
              title={canCreate ? text.newDraftTitle : text.noCreateRight}
              onClick={() => create(view.readOnly ? shownNumber : undefined)}
            >
              <Plus size={16} /> {!narrow && text.newDraft}
            </Button>
            <ArchiveImport
              draft={editingDraft ? draft : undefined}
              onDraft={(id: string) => setVersion({ draft: id })}
              disabled={!canImport}
              opener={importer}
            />
          </div>
          <div className="definitions-section__end">
            {colleagues.length > 0 && (
              <span
                className="definitions-section__people"
                role="img"
                aria-label={text.alsoHere(
                  colleagues.map(colleagueText).join(", "),
                )}
                title={text.alsoHere(colleagues.map(colleagueText).join(", "))}
              >
                {colleagues.slice(0, 3).map((one) => (
                  <Avatar key={one.identity} name={one.identity} size="sm" />
                ))}
              </span>
            )}
            {saveState}
            {saveState && !narrow && (
              <span
                className="definitions-section__separator"
                aria-hidden="true"
              />
            )}
            {!narrow && (
              <>
                <Button
                  variant="quiet"
                  disabled={!canCompare}
                  title={
                    canCompare
                      ? undefined
                      : comparing
                        ? text.comparingNow
                        : text.nothingToCompare
                  }
                  onClick={() => setChanges(true)}
                >
                  {text.viewChanges}
                </Button>
                <Button
                  variant="quiet"
                  disabled={!canImport}
                  title={canImport ? text.importHint : text.noCreateRight}
                  aria-label={text.importLabel}
                  onClick={() => importer.current?.()}
                >
                  <Upload size={16} />
                  <span className="definitions-section__text">
                    {text.importLabel}
                  </span>
                </Button>
                <Button
                  variant="quiet"
                  disabled={!exported}
                  title={exported ? text.exportHint : text.nothingToExport}
                  aria-label={text.export}
                  onClick={exportPack}
                >
                  <Download size={16} />
                  <span className="definitions-section__text">
                    {text.export}
                  </span>
                </Button>
              </>
            )}
            {!(narrow && pending) && (
              <IconButton
                label={text.reload}
                onClick={() => (pending ? open("reload") : void reload())}
              >
                <Refresh />
              </IconButton>
            )}
            {view.readOnly ? (
              <Button
                variant="primary"
                disabled={!canCreate || busy}
                title={canCreate ? undefined : text.noCreateRight}
                onClick={() => create(shownNumber)}
              >
                {narrow ? text.editShort : text.editInDraft}
              </Button>
            ) : (
              !(narrow && pending) && (
                <>
                  {!narrow && (
                    <Button
                      variant="outline"
                      disabled={tryReason !== undefined || busy}
                      title={tryReason ?? text.tryHint}
                      onClick={() => open("try")}
                    >
                      {text.try}
                    </Button>
                  )}
                  <Button
                    variant={pending ? "outline" : "primary"}
                    disabled={publishReason !== undefined || busy}
                    title={publishReason}
                    onClick={() => open("publish")}
                  >
                    {text.publish}
                  </Button>
                </>
              )
            )}
            <Menu
              label={text.more}
              items={[
                ...(narrow
                  ? [
                      {
                        key: "try",
                        label: text.try,
                        disabled: tryReason !== undefined || busy,
                        onSelect: () => open("try"),
                      },
                      {
                        key: "compare",
                        label: text.viewChanges,
                        disabled: !canCompare,
                        onSelect: () => setChanges(true),
                      },
                      {
                        key: "import",
                        label: text.importLabel,
                        disabled: !canImport,
                        onSelect: () => importer.current?.(),
                      },
                      {
                        key: "export",
                        label: text.export,
                        disabled: !exported,
                        onSelect: exportPack,
                      },
                    ]
                  : []),
                ...(narrow && pending && !view.readOnly
                  ? [
                      {
                        key: "publish",
                        label: text.publish,
                        disabled: true,
                        onSelect: () => {},
                      },
                    ]
                  : []),
                {
                  key: "source",
                  label: text.allYaml,
                  onSelect: () =>
                    void navigate({
                      to: "/definition-source",
                      search: versionSearch(shownParam),
                      state: (state) => ({
                        ...state,
                        definitionsFrom: router.state.location.href,
                      }),
                    }),
                },
                ...(editingDraft
                  ? [
                      {
                        key: "delete",
                        label: text.discard,
                        danger: true,
                        disabled: !can("delete-definitions-draft") || busy,
                        onSelect: () => open("discard"),
                      },
                    ]
                  : []),
              ]}
            />
          </div>
        </div>
      </FrameActions>
      {notices && (
        <section className="draft-bar" aria-label={text.notices}>
          {view.readOnly && shownNumber !== undefined && view.loaded && (
            <div className="draft-bar__conflicts">
              <Notice
                tone="info"
                actions={
                  canCreate ? (
                    <Button
                      variant="outline"
                      onClick={() => create(shownNumber)}
                    >
                      {text.editInDraft}
                    </Button>
                  ) : undefined
                }
              >
                {view.version
                  ? text.versionNotice(
                      shownNumber,
                      formatDateTime(view.version.publishedAt),
                    )
                  : text.versionNoticeShort(shownNumber)}
              </Notice>
            </div>
          )}
          {behind && view.current && (
            <div className="draft-bar__conflicts">
              <Notice
                tone="warning"
                actions={
                  <Button
                    variant="outline"
                    disabled={updating.busy || updateReason !== undefined}
                    title={updateReason}
                    onClick={() => void updating.update()}
                  >
                    {updating.busy
                      ? text.updating
                      : text.updateFrom(view.current.version)}
                  </Button>
                }
              >
                {text.behindNotice(draft.baseVersion, view.current.version)}
              </Notice>
            </div>
          )}
          {updating.failure && (
            <p className="draft-bar__failure" role="alert">
              {updating.failure}
            </p>
          )}
          {conflicts && conflicts.count > 0 && (
            <div className="draft-bar__conflicts">
              <Notice
                tone="warning"
                actions={
                  <Button variant="outline" onClick={conflicts.open}>
                    {text.resolve}
                  </Button>
                }
              >
                {text.conflicts(conflicts.count, conflicts.who)}
              </Notice>
            </div>
          )}
          {failure && dialog === undefined && (
            <p className="draft-bar__failure" role="alert">
              {failure}
            </p>
          )}
          {notice && (
            <p className="draft-bar__notice" role="status">
              {notice}
            </p>
          )}
        </section>
      )}
      <ConflictPanel editing={updating.editing} />
      {dialog === "try" && draft && (
        <TrialDialog
          draft={draft}
          workflow={workflow}
          close={() => setDialog(undefined)}
        />
      )}
      <Dialog
        open={dialog === "publish"}
        title={text.publishTitle}
        description={text.publishDescription}
        onClose={() => setDialog(undefined)}
        beforeClose={() => !busy}
        footer={
          <>
            <Button disabled={busy} onClick={() => setDialog(undefined)}>
              {text.cancel}
            </Button>
            {checkedDraft && (
              <Button
                variant="primary"
                disabled={
                  busy || stale || refused || (lateCheck && !asIs)
                }
                onClick={() => void publish()}
              >
                {busy ? text.publishing : text.publish}
              </Button>
            )}
          </>
        }
      >
        {dialog === "publish" && check !== undefined && "reading" in check && (
          <p className="draft-changes__empty" role="status">
            {text.readingDraft}
          </p>
        )}
        {dialog === "publish" && check !== undefined && "failed" in check && (
          <p className="draft-bar__failure" role="alert">
            {check.failed}
          </p>
        )}
        {dialog === "publish" &&
          check !== undefined &&
          "published" in check &&
          !check.draft && (
            <Notice
              tone="warning"
              actions={
                <Button variant="outline" onClick={() => void reload()}>
                  {text.reload}
                </Button>
              }
            >
              {check.version &&
              (view.current === undefined ||
                check.version.version > view.current.version)
                ? text.publishedMeanwhile(
                    check.version.author === me
                      ? undefined
                      : check.version.author,
                    check.version.version,
                    formatWhen(check.version.publishedAt),
                  )
                : text.draftGone}
            </Notice>
          )}
        {dialog === "publish" &&
          checkedDraft &&
          check !== undefined &&
          "published" in check &&
          check.since !== revisionKey(checkedDraft) && (
            <div className="draft-bar__since">
              <Notice tone="warning">
                {changedSince({
                  revision: checkedDraft.revision,
                  author: checkedDraft.author,
                  savedAt: checkedDraft.savedAt,
                })}
              </Notice>
            </div>
          )}
        {dialog === "publish" &&
          lateCheck &&
          checkedDraft &&
          check &&
          "published" in check &&
          check.version && (
            <div className="draft-bar__behind">
              <Notice
                tone="warning"
                actions={
                  <Button
                    variant="outline"
                    disabled={busy}
                    onClick={() => {
                      setDialog(undefined);
                      void updating.update();
                    }}
                  >
                    {text.updateFirst}
                  </Button>
                }
              >
                {text.publishBehind(
                  checkedDraft.baseVersion,
                  check.version.version,
                )}
              </Notice>
              <label className="draft-bar__as-is">
                <input
                  type="checkbox"
                  checked={asIs}
                  disabled={busy}
                  onChange={(event) => setAsIs(event.target.checked)}
                />
                {text.publishAsIs}
              </label>
              {asIs && (
                <section
                  className="draft-bar__lost"
                  aria-label={text.lostTitle}
                >
                  <h3>{text.lostTitle}</h3>
                  {check.base && (
                    <>
                      <ChangeList
                        changes={definitionChanges(check.base, check.published)}
                      />
                      <ProjectChanges
                        before={check.base}
                        after={check.published}
                      />
                    </>
                  )}
                  {!!checkedDraft.baseVersion && (
                    <AssetChanges
                      before={{ version: checkedDraft.baseVersion }}
                      after={{ version: check.version.version }}
                    />
                  )}
                </section>
              )}
            </div>
          )}
        {dialog === "publish" &&
          checkedDraft &&
          check &&
          "published" in check && (
            <>
              <ChangeList
                changes={definitionChanges(
                  check.published,
                  checkedDraft.definitions,
                )}
              />
              <ProjectChanges
                before={check.published}
                after={checkedDraft.definitions}
              />
              <AffectedPaths paths={check.checks?.affected ?? []} />
              <RoleChanges changes={check.checks?.roleChanges ?? []} />
              {!can("validate-definitions-draft") && (
                <p className="draft-changes__empty">{text.checksUnknown}</p>
              )}
            </>
          )}
        {dialog === "publish" && checkedDraft && (
          <label className="draft-version-name">
            <span>
              {text.versionName} <small>{text.optional}</small>
            </span>
            <input
              value={versionName}
              maxLength={maxVersionName}
              placeholder={text.versionNamePlaceholder}
              aria-describedby={`${metadataId}-name`}
              onChange={(event) => setVersionName(event.target.value)}
            />
            <small id={`${metadataId}-name`}>
              {text.versionNameCount([...versionName].length, maxVersionName)}
            </small>
          </label>
        )}
        {dialog === "publish" && checkedDraft && (
          <fieldset
            className="draft-metadata"
            aria-describedby={`${metadataId}-hint`}
          >
            <legend>{text.metadata}</legend>
            <p id={`${metadataId}-hint`} className="draft-metadata__hint">
              {text.metadataHint}
            </p>
            <div className="draft-metadata__rows" ref={rowList}>
              {rows.map((row, at) => {
                const found = checked ? metadata.problems[at] : {};
                const keyError = `${metadataId}-${at}-key`;
                const valueError = `${metadataId}-${at}-value`;
                const write = (patch: Partial<MetadataRow>) =>
                  setRows(
                    rows.map((one, index) =>
                      index === at ? { ...one, ...patch } : one,
                    ),
                  );
                return (
                  <div key={at} className="draft-metadata__row">
                    <input
                      aria-label={text.key(at + 1)}
                      placeholder={text.keyPlaceholder}
                      value={row.key}
                      spellCheck={false}
                      autoCapitalize="none"
                      aria-invalid={found.key ? true : undefined}
                      aria-describedby={found.key ? keyError : undefined}
                      onChange={(event) => write({ key: event.target.value })}
                    />
                    <span aria-hidden="true">=</span>
                    <input
                      aria-label={text.value(at + 1)}
                      placeholder={text.valuePlaceholder}
                      value={row.value}
                      spellCheck={false}
                      aria-invalid={found.value ? true : undefined}
                      aria-describedby={found.value ? valueError : undefined}
                      onChange={(event) => write({ value: event.target.value })}
                    />
                    <IconButton
                      label={text.removeEntry(at + 1)}
                      onClick={() =>
                        setRows(rows.filter((_, index) => index !== at))
                      }
                    >
                      <Close />
                    </IconButton>
                    {found.key && (
                      <p id={keyError} className="draft-metadata__error">
                        {text.keyProblem(
                          at + 1,
                          metadataProblemText(found.key),
                        )}
                      </p>
                    )}
                    {found.value && (
                      <p id={valueError} className="draft-metadata__error">
                        {text.valueProblem(
                          at + 1,
                          metadataProblemText(found.value, row.value),
                        )}
                      </p>
                    )}
                  </div>
                );
              })}
            </div>
            <Button
              variant="quiet"
              disabled={busy || rows.length >= maxMetadataEntries}
              onClick={() => setRows([...rows, { key: "", value: "" }])}
            >
              <Plus size={16} /> {text.addEntry}
            </Button>
            {checked && metadata.tooMany && (
              <p className="draft-metadata__error">{text.tooMany}</p>
            )}
            {checked && metadataInvalid && (
              <p className="draft-bar__failure" role="alert">
                {text.fixMetadata}
              </p>
            )}
          </fieldset>
        )}
        {failure && (
          <div className="draft-bar__refusal" role="alert">
            <p className="draft-bar__failure">{failure}</p>
            {stale && (
              <Button
                variant="outline"
                disabled={busy}
                onClick={() =>
                  void readPublication(
                    revisionKey(
                      check && "published" in check ? check.draft : draft,
                    ),
                  )
                }
              >
                {text.reload}
              </Button>
            )}
          </div>
        )}
      </Dialog>
      <ConfirmDialog
        open={dialog === "discard"}
        title={text.discardTitle(draft ? draftLabel(draft) : "")}
        description={text.discardDescription}
        confirmLabel={text.discard}
        cancelLabel={text.keep}
        tone="danger"
        busy={busy}
        onCancel={() => setDialog(undefined)}
        onConfirm={() => void discard()}
      />
      <ConfirmDialog
        open={dialog === "reload"}
        title={text.reloadTitle}
        description={text.reloadDescription}
        confirmLabel={text.reload}
        cancelLabel={text.keepEditing}
        tone="danger"
        onCancel={() => setDialog(undefined)}
        onConfirm={() => void reload()}
      />
      <DraftDialog
        open={dialog === "create"}
        from={startFrom}
        versions={view.versions?.items ?? []}
        current={view.current}
        onClose={() => setDialog(undefined)}
        onOpen={(id) => setVersion({ draft: id })}
      />
    </>
  );
}

const messages = defineMessages({
  en: {
    definitions: "Definitions",
    versionName: "Version name",
    optional: "(optional)",
    versionNamePlaceholder: "For example Cypress 15",
    versionNameCount: (count: number, max: number) =>
      `${count}/${max} characters`,
    unsavedShort: "Unsaved changes",
    saving: "Saving…",
    saved: "Saved",
    importHint:
      "Import an exported archive or YAML files into the draft shown, or into a new draft.",
    exportHint: "Download the definitions shown with their assets.",
    editInDraft: "Edit in a draft",
    editShort: "Edit",
    allYaml: "View all as YAML",
    versionNotice: (version: number, at: string) =>
      `Version ${version} published ${at}, read only.`,
    versionNoticeShort: (version: number) => `Version ${version}, read only.`,
    bar: "Definitions version",
    shown: "Version shown",
    draft: "Draft",
    unpublished: "Unpublished changes",
    publishedVersions: "Published versions",
    current: "Current published version",
    older: "Show older versions",
    loadingVersions: "Loading versions…",
    noVersion: "No published version",
    by: (author: string) => `by ${author}`,
    migration: "recorded at upgrade",
    count: (count: number) =>
      count === 0
        ? "no changes"
        : count === 1
          ? "1 change"
          : `${count} changes`,
    revision: (revision: number) => `revision ${revision}`,
    publishedBy: (at: string, author: string) => `Published ${at} by ${author}`,
    recorded: (at: string) =>
      `Recorded ${at} at upgrade, from the definitions already published`,
    metadataOf: (version: number) => `Metadata of version ${version}`,
    allMetadata: (count: number) => `Show all ${count} metadata`,
    lessMetadata: "Show less",
    saveFirst: "Save or cancel the changes on this page before publishing.",
    try: "Try",
    tryHint: "Run a workflow, a step or a job of this draft",
    saveFirstTry: "Save or cancel the changes on this page before trying it.",
    noTryRight: "You cannot start trials.",
    noDraftToTry: "Choose or create a draft to try.",
    comparingNow: "The changes are shown.",
    nothingToCompare: "There is no earlier version to compare with.",
    noCreateRight: "You cannot create a draft to import into.",
    noEditRight: "You cannot change the draft.",
    nothingToExport: "Nothing to export yet.",
    noEdits: "No changes on this page.",
    saveHint: "Save the changes on this page to the draft.",
    save: "Save to draft",
    noPublishRight: "You cannot publish the draft.",
    noDraft: "Choose or create a draft to publish.",
    viewChanges: "Compare",
    notices: "Draft notices",
    fromNothing: "from nothing",
    export: "Export",
    discard: "Delete the draft",
    publish: "Publish draft",
    publishing: "Publishing…",
    back: "Back",
    newDraft: "New",
    newDraftTitle: "New draft",
    importLabel: "Import",
    more: "More actions",
    drafts: "Drafts",
    since: (version: number) => `since v${version}`,
    behindNotice: (base: number | undefined, current: number) =>
      `${
        !base
          ? "This draft started before any published version"
          : `This draft started from v${base}`
      }; the current version is v${current}.`,
    updateFrom: (version: number) => `Update from v${version}`,
    updating: "Updating…",
    updated: (version?: number) =>
      version === undefined
        ? "The draft was updated."
        : `The draft was updated from v${version}.`,
    saveFirstUpdate: "Save or cancel the changes on this page before updating.",
    publishBehind: (base: number | undefined, current: number) =>
      `${
        !base
          ? "This draft started before any published version"
          : `This draft started from v${base}`
      }, and v${current} is the current version. Update it first to keep the changes published since, or publish it as it is.`,
    updateFirst: "Update first",
    publishAsIs: "Publish as it is: the changes published since are undone",
    lostTitle: "Changes published since the draft started, which this undoes",
    behindNow:
      "The draft assets or published version changed. Reload and review the changes.",
    reload: "Reload",
    publishTitle: "Publish the draft?",
    publishDescription:
      "These changes are published together as a new version. Runs already started keep their version.",
    metadata: "Metadata (optional)",
    metadataHint:
      "Recorded with the version, for example ticket = FAC-12. Keys use a–z, 0–9, “.”, “-” and “_”; values are one line of text.",
    key: (n: number) => `Metadata ${n} key`,
    value: (n: number) => `Metadata ${n} value`,
    keyPlaceholder: "key",
    valuePlaceholder: "value",
    removeEntry: (n: number) => `Remove metadata ${n}`,
    addEntry: "Add metadata",
    keyProblem: (n: number, problem: string) => `Key ${n}: ${problem}`,
    valueProblem: (n: number, problem: string) => `Value ${n}: ${problem}`,
    tooMany: `At most ${maxMetadataEntries} metadata entries.`,
    fixMetadata: "Correct the metadata before publishing.",
    cancel: "Cancel",
    discardTitle: (name: string) => `Delete the draft ${name}?`,
    discardDescription:
      "Its changes and its assets are deleted. Published versions and other drafts remain unchanged.",
    keep: "Keep the draft",
    discardFailed: "Unable to delete the draft.",
    reloadTitle: "Reload the draft?",
    reloadDescription:
      "The latest saved draft replaces the unsaved changes on this page.",
    keepEditing: "Keep editing",
    alsoHere: (people: string) => `Also on the draft: ${people}`,
    conflicts: (count: number, who: string) =>
      count === 1
        ? `Your edits and those of ${who} change the same field differently.`
        : `Your edits and those of ${who} change ${count} fields differently.`,
    resolve: "Resolve",
    readingDraft: "Reading the current draft…",
    checksUnknown:
      "Listing the paths and roles this publication changes needs the permission to edit drafts.",
    changedSince: (author: string | undefined, when: string) =>
      `${author ? `Changed by ${author}` : "Changed"}${when ? ` ${when}` : ""} since you last loaded it.`,
    changedInOtherTab: (when: string) =>
      `Changed in your other tab${when ? ` ${when}` : ""} since you last loaded it.`,
    publishedMeanwhile: (
      author: string | undefined,
      version: number,
      when: string,
    ) =>
      `${
        author === undefined ? "You published" : `${author} published`
      } v${version} ${when}. This draft no longer exists.`,
    copyEdits: "This draft was published or deleted. Copy your edits before leaving.",
    draftGone:
      "The draft no longer exists: it was published or deleted meanwhile.",
    published: "Draft published.",
    discarded: "Draft deleted. Published versions are unchanged.",
    noChanges: "No workflow or endpoint changed.",
    kind: (kind: DefinitionKind): string =>
      kind === "workflows" ? "Workflows" : "Endpoints",
    change: (change: Change, _kind: DefinitionKind) =>
      ({ added: "New", modified: "Modified", removed: "Deleted" })[change],
    group: (change: Change, _kind: DefinitionKind) =>
      ({ added: "Added", modified: "Modified", removed: "Deleted" })[change],
    groupLabel: (change: Change, kind: DefinitionKind) =>
      `${kind === "workflows" ? "Workflows" : "Endpoints"} ${
        { added: "added", modified: "modified", removed: "deleted" }[change]
      }`,
  },
  fr: {
    definitions: "Définitions",
    versionName: "Nom de la version",
    optional: "(facultatif)",
    versionNamePlaceholder: "Par exemple Cypress 15",
    versionNameCount: (count, max) => `${count}/${max} caractères`,
    unsavedShort: "Modifications non enregistrées",
    saving: "Enregistrement…",
    saved: "Enregistré",
    importHint:
      "Importer une archive exportée ou des fichiers YAML dans le brouillon affiché, ou dans un nouveau brouillon.",
    exportHint: "Télécharger les définitions affichées avec leurs assets.",
    editInDraft: "Modifier dans un brouillon",
    editShort: "Modifier",
    allYaml: "Tout voir en YAML",
    versionNotice: (version, at) =>
      `Version ${version} publiée le ${at}, en lecture seule.`,
    versionNoticeShort: (version) => `Version ${version}, en lecture seule.`,
    bar: "Version des définitions",
    shown: "Version affichée",
    draft: "Brouillon",
    unpublished: "Modifications non publiées",
    publishedVersions: "Versions publiées",
    current: "Version publiée actuelle",
    older: "Afficher des versions plus anciennes",
    loadingVersions: "Chargement des versions…",
    noVersion: "Aucune version publiée",
    by: (author) => `par ${author}`,
    migration: "enregistrée à la mise à niveau",
    count: (count) =>
      count === 0
        ? "aucune modification"
        : count === 1
          ? "1 modification"
          : `${count} modifications`,
    revision: (revision) => `révision ${revision}`,
    publishedBy: (at, author) => `Publiée le ${at} par ${author}`,
    recorded: (at) =>
      `Enregistrée le ${at} à la mise à niveau, depuis les définitions déjà publiées`,
    metadataOf: (version) => `Métadonnées de la version ${version}`,
    allMetadata: (count) => `Afficher les ${count} métadonnées`,
    lessMetadata: "Afficher moins",
    saveFirst:
      "Enregistrez ou annulez les modifications de cette page avant de publier.",
    comparingNow: "Les modifications sont affichées.",
    nothingToCompare: "Aucune version précédente à comparer.",
    noCreateRight: "Vous ne pouvez pas créer de brouillon où importer.",
    noEditRight: "Vous ne pouvez pas modifier le brouillon.",
    nothingToExport: "Rien à exporter pour le moment.",
    noEdits: "Aucune modification en cours sur cette page.",
    saveHint: "Enregistrer dans le brouillon les modifications de cette page.",
    save: "Enregistrer",
    noPublishRight: "Vous ne pouvez pas publier le brouillon.",
    try: "Essayer",
    tryHint: "Exécuter un workflow, une étape ou un job de ce brouillon",
    saveFirstTry:
      "Enregistrez ou annulez les modifications de cette page avant de l'essayer.",
    noTryRight: "Vous ne pouvez pas lancer d'essais.",
    noDraftToTry: "Choisissez ou créez un brouillon à essayer.",
    noDraft: "Choisissez ou créez un brouillon pour publier.",
    viewChanges: "Comparer",
    notices: "Avis sur le brouillon",
    fromNothing: "partie de zéro",
    export: "Exporter",
    discard: "Supprimer le brouillon",
    publish: "Publier",
    publishing: "Publication…",
    back: "Retour",
    newDraft: "Nouveau",
    newDraftTitle: "Nouveau brouillon",
    importLabel: "Importer",
    more: "Autres actions",
    drafts: "Brouillons",
    since: (version) => `depuis v${version}`,
    behindNotice: (base, current) =>
      `${
        !base
          ? "Ce brouillon est parti avant toute version publiée"
          : `Ce brouillon est parti de v${base}`
      } ; la version actuelle est v${current}.`,
    updateFrom: (version) => `Mettre à jour depuis v${version}`,
    updating: "Mise à jour…",
    updated: (version) =>
      version === undefined
        ? "Le brouillon a été mis à jour."
        : `Le brouillon a été mis à jour depuis v${version}.`,
    saveFirstUpdate:
      "Enregistrez ou annulez les modifications de cette page avant la mise à jour.",
    publishBehind: (base, current) =>
      `${
        !base
          ? "Ce brouillon est parti avant toute version publiée"
          : `Ce brouillon est parti de v${base}`
      }, et la version actuelle est v${current}. Mettez-le d'abord à jour pour garder les changements publiés depuis, ou publiez-le tel quel.`,
    updateFirst: "Mettre à jour d'abord",
    publishAsIs:
      "Publier tel quel : les changements publiés depuis sont annulés",
    lostTitle:
      "Changements publiés depuis le départ du brouillon, que la publication annule",
    behindNow:
      "Les fichiers du brouillon ou la version publiée ont changé. Rechargez et vérifiez les changements.",
    reload: "Recharger",
    publishTitle: "Publier le brouillon ?",
    publishDescription:
      "Ces modifications sont publiées ensemble dans une nouvelle version. Les runs déjà démarrés gardent leur version.",
    metadata: "Métadonnées (facultatif)",
    metadataHint:
      "Enregistrées avec la version, par exemple ticket = FAC-12. Les clés utilisent a–z, 0–9, « . », « - » et « _ » ; une valeur tient sur une ligne.",
    key: (n) => `Clé de la métadonnée ${n}`,
    value: (n) => `Valeur de la métadonnée ${n}`,
    keyPlaceholder: "clé",
    valuePlaceholder: "valeur",
    removeEntry: (n) => `Retirer la métadonnée ${n}`,
    addEntry: "Ajouter une métadonnée",
    keyProblem: (n, problem) => `Clé ${n} : ${problem}`,
    valueProblem: (n, problem) => `Valeur ${n} : ${problem}`,
    tooMany: `${maxMetadataEntries} métadonnées au maximum.`,
    fixMetadata: "Corrigez les métadonnées avant de publier.",
    cancel: "Annuler",
    discardTitle: (name) => `Supprimer le brouillon ${name} ?`,
    discardDescription:
      "Ses modifications et ses assets sont supprimés. Les versions publiées et les autres brouillons ne changent pas.",
    keep: "Conserver le brouillon",
    discardFailed: "Impossible de supprimer le brouillon.",
    reloadTitle: "Recharger le brouillon ?",
    reloadDescription:
      "Le dernier brouillon enregistré remplace les modifications non enregistrées de cette page.",
    keepEditing: "Continuer à modifier",
    alsoHere: (people) => `Aussi sur le brouillon : ${people}`,
    conflicts: (count, who) =>
      count === 1
        ? `Vos modifications et celles de ${who} changent le même champ différemment.`
        : `Vos modifications et celles de ${who} changent ${count} champs différemment.`,
    resolve: "Résoudre",
    readingDraft: "Lecture du brouillon actuel…",
    checksUnknown:
      "Lister les chemins et les rôles que cette publication change demande la permission de modifier les brouillons.",
    changedSince: (author, when) =>
      `${author ? `Modifié par ${author}` : "Modifié"}${when ? ` ${when}` : ""} depuis votre dernier chargement.`,
    changedInOtherTab: (when) =>
      `Modifié dans votre autre onglet${when ? ` ${when}` : ""} depuis votre dernier chargement.`,
    publishedMeanwhile: (author, version, when) =>
      `${
        author === undefined ? "Vous avez publié" : `${author} a publié`
      } la v${version} ${when}. Ce brouillon n'existe plus.`,
    copyEdits: "Ce brouillon a été publié ou supprimé. Copiez vos modifications avant de quitter la page.",
    draftGone:
      "Le brouillon n'existe plus : il a été publié ou supprimé entre-temps.",
    published: "Brouillon publié.",
    discarded: "Brouillon supprimé. Les versions publiées sont inchangées.",
    noChanges: "Aucun workflow ni aucun endpoint n'a changé.",
    kind: (kind) => (kind === "workflows" ? "Workflows" : "Endpoints"),
    change: (change, _kind) =>
      ({ added: "Nouveau", modified: "Modifié", removed: "Supprimé" })[change],
    group: (change, _kind) =>
      ({ added: "Ajoutés", modified: "Modifiés", removed: "Supprimés" })[
        change
      ],
    groupLabel: (change, kind) =>
      kind === "workflows"
        ? `Workflows ${
            {
              added: "ajoutés",
              modified: "modifiés",
              removed: "supprimés",
            }[change]
          }`
        : `Endpoints ${
            {
              added: "ajoutés",
              modified: "modifiés",
              removed: "supprimés",
            }[change]
          }`,
  },
});
