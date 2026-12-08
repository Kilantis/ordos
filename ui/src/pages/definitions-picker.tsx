// The definitions shown, as a chip in the trail: a menu of the drafts and the
// published versions, and a panel describing each of them.
import { useState } from "react";
import type { ReactElement } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { FormPanel } from "../../../design-system/src/components/FormPanel";
import { Popover } from "../../../design-system/src/components/Popover";
import { ChevronDown, Plus } from "../../../design-system/src/components/icons";
import type { DefinitionsVersionSummary, DraftSummary } from "../api/api";
import { formatDateTime } from "../format";
import { draftLabel } from "./definitions-drafts";
import { draftBehind, versionDate } from "./definitions-versions";
import type { DefinitionsView, VersionParam } from "./definitions-versions";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./definitions-picker.css";

// "v3", or "v3 · Cypress 15" for a named version.
export function versionTitle(version: DefinitionsVersionSummary): string {
  return version.name
    ? `v${version.version} · ${version.name}`
    : `v${version.version}`;
}

// The drafts of the view, with the draft shown even when the list lacks it.
function draftsOf(view: DefinitionsView): DraftSummary[] {
  const drafts = [...(view.drafts ?? [])];
  if (view.draft && !drafts.some((one) => one.id === view.draft!.id))
    drafts.unshift(view.draft);
  return drafts;
}

// The listed versions, most recent first, with the version shown.
function versionsOf(view: DefinitionsView): DefinitionsVersionSummary[] {
  const listed = [...(view.versions?.items ?? [])];
  if (
    view.version &&
    !listed.some((one) => one.version === view.version!.version)
  )
    listed.push(view.version);
  if (
    view.current &&
    !listed.some((one) => one.version === view.current!.version)
  )
    listed.push(view.current);
  return listed.sort((a, b) => b.version - a.version);
}

export function DefinitionsPicker({
  view,
  choose,
  create,
}: {
  view: DefinitionsView;
  // Undefined shows the current published version.
  choose: (next: VersionParam | undefined) => void;
  // Start a new draft from a version, the current one when undefined.
  create?: (from?: number) => void;
}): ReactElement {
  const text = useMessages(messages);
  const [panel, setPanel] = useState(false);
  const draft = view.choice === "draft" ? view.draft : undefined;
  const shownNumber =
    typeof view.choice === "number"
      ? view.choice
      : (view.version?.version ?? view.current?.version);
  const versions = versionsOf(view);
  const drafts = draftsOf(view);
  const shownVersion = versions.find((one) => one.version === shownNumber);
  const label = draft
    ? draftLabel(draft)
    : shownVersion
      ? versionTitle(shownVersion)
      : text.current;

  function pick(next: VersionParam | undefined): void {
    setPanel(false);
    choose(next);
  }
  const openVersion = (number: number) =>
    pick(number === view.current?.version ? undefined : number);

  return (
    <>
      <Popover
        label={text.label}
        align="start"
        surfaceClassName="definitions-picker__surface"
        renderTrigger={(props) => (
          <button
            {...props}
            className="definitions-picker__chip"
            aria-label={text.shown(label)}
          >
            <span
              className={`definitions-picker__dot definitions-picker__dot--${draft ? "draft" : "published"}`}
              aria-hidden="true"
            />
            <span className="definitions-picker__label">{label}</span>
            <ChevronDown size={14} />
          </button>
        )}
      >
        {(close) => (
          <div className="definitions-picker">
            <p className="definitions-picker__group">{text.drafts}</p>
            {drafts.length === 0 && (
              <p className="definitions-picker__empty">{text.noDraft}</p>
            )}
            {drafts.map((one) => (
              <button
                key={one.id}
                type="button"
                className="definitions-picker__item"
                aria-label={[
                  draftLabel(one),
                  draftBehind(one, view.current) && text.behind,
                  one.baseVersion
                    ? text.since(one.baseVersion)
                    : text.fromNothing,
                ]
                  .filter(Boolean)
                  .join(", ")}
                aria-current={draft?.id === one.id ? "true" : undefined}
                onClick={() => {
                  close();
                  pick({ draft: one.id });
                }}
              >
                <span
                  className="definitions-picker__dot definitions-picker__dot--draft"
                  aria-hidden="true"
                />
                <span className="definitions-picker__name">
                  {draftLabel(one)}
                </span>
                {draftBehind(one, view.current) && (
                  <span className="definitions-picker__behind">
                    {text.behind}
                  </span>
                )}
                <span className="definitions-picker__meta">
                  {one.baseVersion
                    ? text.since(one.baseVersion)
                    : text.fromNothing}
                </span>
              </button>
            ))}
            <hr />
            <p className="definitions-picker__group">{text.versions}</p>
            {view.versions === undefined && (
              <button
                type="button"
                className="definitions-picker__item"
                aria-current={!draft ? "true" : undefined}
                onClick={() => {
                  close();
                  pick(undefined);
                }}
              >
                <span
                  className="definitions-picker__dot definitions-picker__dot--published"
                  aria-hidden="true"
                />
                <span className="definitions-picker__name">{text.current}</span>
              </button>
            )}
            <div className="definitions-picker__versions">
              {versions.map((one) => (
                <button
                  key={one.version}
                  type="button"
                  className="definitions-picker__item"
                  aria-label={[
                    versionTitle(one),
                    one.version === view.current?.version && text.currentShort,
                    versionDate(one.publishedAt),
                  ]
                    .filter(Boolean)
                    .join(", ")}
                  aria-current={
                    !draft && shownNumber === one.version ? "true" : undefined
                  }
                  onClick={() => {
                    close();
                    openVersion(one.version);
                  }}
                >
                  <span
                    className={`definitions-picker__dot definitions-picker__dot--${one.version === view.current?.version ? "published" : "old"}`}
                    aria-hidden="true"
                  />
                  <span className="definitions-picker__name">
                    {versionTitle(one)}
                  </span>
                  {one.version === view.current?.version && (
                    <span className="definitions-picker__current">
                      {text.currentShort}
                    </span>
                  )}
                  <span className="definitions-picker__meta">
                    {versionDate(one.publishedAt)}
                  </span>
                </button>
              ))}
              {view.versions?.more && (
                <button
                  type="button"
                  className="definitions-picker__more"
                  disabled={view.versions.loading}
                  onClick={() => view.versions?.loadMore()}
                >
                  {view.versions.loading ? text.loading : text.older}
                </button>
              )}
              {view.versions?.error && (
                <p className="definitions-picker__empty" role="alert">
                  {view.versions.error}
                </p>
              )}
            </div>
            <hr />
            <button
              type="button"
              className="definitions-picker__details"
              onClick={() => {
                close();
                setPanel(true);
              }}
            >
              {text.details}
            </button>
          </div>
        )}
      </Popover>
      <FormPanel
        open={panel}
        title={text.panelTitle}
        onClose={() => setPanel(false)}
      >
        <div className="definitions-panel">
          <div className="definitions-panel__group">
            <h3>{text.drafts}</h3>
            {create && (
              <Button
                variant="quiet"
                onClick={() => {
                  setPanel(false);
                  create();
                }}
              >
                <Plus size={16} /> {text.newDraft}
              </Button>
            )}
          </div>
          {drafts.length === 0 && (
            <p className="definitions-panel__empty">{text.noDraft}</p>
          )}
          {drafts.map((one) => {
            const shown = draft?.id === one.id;
            return (
              <article
                key={one.id}
                className="definitions-panel__card"
                aria-current={shown ? "true" : undefined}
              >
                <h4>
                  <span
                    className="definitions-picker__dot definitions-picker__dot--draft"
                    aria-hidden="true"
                  />
                  {draftLabel(one)}
                  {draftBehind(one, view.current) && (
                    <span className="definitions-picker__behind">
                      {text.behind}
                    </span>
                  )}
                </h4>
                <p>
                  {[
                    one.baseVersion
                      ? text.sinceLong(one.baseVersion)
                      : text.fromNothing,
                    one.createdBy && text.createdBy(one.createdBy),
                    one.savedAt &&
                      text.saved(
                        one.revision,
                        formatDateTime(one.savedAt),
                        one.author,
                      ),
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </p>
                <div className="definitions-panel__actions">
                  {shown ? (
                    <span className="definitions-panel__shown">
                      {text.shownNow}
                    </span>
                  ) : (
                    <Button
                      variant="outline"
                      onClick={() => pick({ draft: one.id })}
                    >
                      {text.open}
                    </Button>
                  )}
                </div>
              </article>
            );
          })}
          <div className="definitions-panel__group">
            <h3>{text.versions}</h3>
          </div>
          {versions.map((one) => {
            const shown = !draft && shownNumber === one.version;
            const metadata = Object.entries(one.metadata ?? {})
              .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
              .map(([key, value]) => `${key} = ${value}`);
            return (
              <article
                key={one.version}
                className="definitions-panel__card"
                aria-current={shown ? "true" : undefined}
              >
                <h4>
                  <span
                    className={`definitions-picker__dot definitions-picker__dot--${one.version === view.current?.version ? "published" : "old"}`}
                    aria-hidden="true"
                  />
                  {versionTitle(one)}
                  {one.version === view.current?.version && (
                    <span className="definitions-picker__current">
                      {text.currentShort}
                    </span>
                  )}
                </h4>
                <p>
                  {one.author === "migration"
                    ? text.recorded(formatDateTime(one.publishedAt))
                    : text.publishedBy(
                        formatDateTime(one.publishedAt),
                        one.author,
                      )}
                </p>
                {metadata.length > 0 && (
                  <p className="definitions-panel__metadata">
                    {metadata.join(" · ")}
                  </p>
                )}
                <div className="definitions-panel__actions">
                  {shown ? (
                    <span className="definitions-panel__shown">
                      {text.shownNow}
                    </span>
                  ) : (
                    <Button
                      variant="outline"
                      onClick={() => openVersion(one.version)}
                    >
                      {text.open}
                    </Button>
                  )}
                  {create && (
                    <Button
                      variant="quiet"
                      onClick={() => {
                        setPanel(false);
                        create(one.version);
                      }}
                    >
                      {text.draftFrom}
                    </Button>
                  )}
                </div>
              </article>
            );
          })}
          {view.versions?.more && (
            <Button
              variant="quiet"
              disabled={view.versions.loading}
              onClick={() => view.versions?.loadMore()}
            >
              {view.versions.loading ? text.loading : text.older}
            </Button>
          )}
        </div>
      </FormPanel>
    </>
  );
}

const messages = defineMessages({
  en: {
    label: "Drafts and versions",
    shown: (label: string) => `Definitions shown: ${label}`,
    drafts: "Drafts",
    versions: "Published versions",
    noDraft: "No draft.",
    behind: "behind",
    since: (version: number) => `from v${version}`,
    sinceLong: (version: number) => `From v${version}`,
    fromNothing: "from no version",
    current: "Current version",
    currentShort: "current",
    older: "Show older versions",
    loading: "Loading…",
    details: "Details of all drafts and versions…",
    panelTitle: "Drafts and versions",
    newDraft: "New",
    createdBy: (who: string) => `created by ${who}`,
    saved: (revision: number, at: string, author?: string) =>
      `revision ${revision}${author ? ` by ${author}` : ""}, ${at}`,
    shownNow: "Shown",
    open: "Open",
    draftFrom: "New draft from it",
    publishedBy: (at: string, author: string) => `Published ${at} by ${author}`,
    recorded: (at: string) => `Recorded ${at} at upgrade`,
  },
  fr: {
    label: "Brouillons et versions",
    shown: (label) => `Définitions affichées : ${label}`,
    drafts: "Brouillons",
    versions: "Versions publiées",
    noDraft: "Aucun brouillon.",
    behind: "en retard",
    since: (version) => `depuis v${version}`,
    sinceLong: (version) => `Depuis v${version}`,
    fromNothing: "sans version de départ",
    current: "Version actuelle",
    currentShort: "actuelle",
    older: "Afficher des versions plus anciennes",
    loading: "Chargement…",
    details: "Détails de tous les brouillons et versions…",
    panelTitle: "Brouillons et versions",
    newDraft: "Nouveau",
    createdBy: (who) => `créé par ${who}`,
    saved: (revision, at, author) =>
      `révision ${revision}${author ? ` par ${author}` : ""}, ${at}`,
    shownNow: "Affiché",
    open: "Ouvrir",
    draftFrom: "Nouveau brouillon depuis",
    publishedBy: (at, author) => `Publiée le ${at} par ${author}`,
    recorded: (at) => `Enregistrée le ${at} à la mise à niveau`,
  },
});
