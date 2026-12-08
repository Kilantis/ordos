import { useEffect } from "react";
import type { ReactElement } from "react";
import { useNavigate } from "@tanstack/react-router";
import { formatDateTime } from "../format";
import { Note } from "../parts/note";
import { DefinitionsBar } from "./definitions-bar";
import { draftLabel } from "./definitions-drafts";
import { DefinitionsTabs } from "./definitions-tabs";
import {
  draftBehind,
  useDefinitionsView,
  versionSearch,
} from "./definitions-versions";
import type { VersionParam } from "./definitions-versions";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./definitions-info.css";

// What the draft or published version shown is: its name, where it started,
// who wrote it and when, and the metadata of a version.
export function DefinitionsInfo({
  version,
}: {
  version?: VersionParam;
}): ReactElement {
  const text = useMessages(messages);
  const view = useDefinitionsView(version);
  const navigate = useNavigate();

  useEffect(() => {
    if (view.redirect)
      void navigate({ to: "/definition-info", search: {}, replace: true });
  }, [view.redirect, navigate]);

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
        : { to: "/definition-info", search: versionSearch(next) },
    );
  }

  const draft = view.choice === "draft" ? view.draft : undefined;
  const shownVersion = draft ? undefined : (view.version ?? view.current);
  const metadata = Object.entries(shownVersion?.metadata ?? {}).sort(
    ([a], [b]) => (a < b ? -1 : a > b ? 1 : 0),
  );
  return (
    <>
      <DefinitionsBar
        view={{ ...view, published: view.published }}
        setVersion={(next) => go(next)}
        changes={false}
        setChanges={(open) => open && go(version, true)}
        unsaved={false}
        reset={() => undefined}
      />
      <DefinitionsTabs
        tab="info"
        version={version}
        view={view}
        shown={view.shown}
      />
      <section className="definitions-info" aria-label={text.info}>
        {draft ? (
          <dl>
            <div>
              <dt>{text.name}</dt>
              <dd>{draftLabel(draft)}</dd>
            </div>
            <div>
              <dt>{text.id}</dt>
              <dd>
                <code>{draft.id}</code>
              </dd>
            </div>
            <div>
              <dt>{text.start}</dt>
              <dd>
                {draft.baseVersion
                  ? text.startedFrom(draft.baseVersion)
                  : text.fromNothing}
                {draftBehind(draft, view.current) &&
                  view.current &&
                  ` · ${text.behind(view.current.version)}`}
              </dd>
            </div>
            {draft.createdBy && (
              <div>
                <dt>{text.createdBy}</dt>
                <dd>{draft.createdBy}</dd>
              </div>
            )}
            <div>
              <dt>{text.lastSaved}</dt>
              <dd>
                {text.revision(draft.revision)}
                {draft.author && ` · ${draft.author}`}
                {draft.savedAt && ` · ${formatDateTime(draft.savedAt)}`}
              </dd>
            </div>
          </dl>
        ) : shownVersion ? (
          <dl>
            <div>
              <dt>{text.version}</dt>
              <dd>
                v{shownVersion.version}
                {shownVersion.version === view.current?.version &&
                  ` · ${text.current}`}
              </dd>
            </div>
            {shownVersion.name && (
              <div>
                <dt>{text.name}</dt>
                <dd>{shownVersion.name}</dd>
              </div>
            )}
            <div>
              <dt>{text.published}</dt>
              <dd>{formatDateTime(shownVersion.publishedAt)}</dd>
            </div>
            <div>
              <dt>{text.author}</dt>
              <dd>
                {shownVersion.author === "migration"
                  ? text.migration
                  : shownVersion.author}
              </dd>
            </div>
            <div>
              <dt>{text.metadata}</dt>
              <dd>
                {metadata.length === 0 ? (
                  <span className="sub">{text.noMetadata}</span>
                ) : (
                  <dl className="definitions-info__metadata">
                    {metadata.map(([key, value]) => (
                      <div key={key}>
                        <dt>
                          <code>{key}</code>
                        </dt>
                        <dd>{value}</dd>
                      </div>
                    ))}
                  </dl>
                )}
              </dd>
            </div>
          </dl>
        ) : (
          <Note>{text.nothing}</Note>
        )}
      </section>
    </>
  );
}

const messages = defineMessages({
  en: {
    reading: "Reading the definitions…",
    info: "Info about the definitions shown",
    name: "Name",
    id: "Identifier",
    start: "Starting point",
    startedFrom: (version: number) => `Version ${version}`,
    fromNothing: "Nothing: empty draft",
    behind: (version: number) => `the current version is ${version}`,
    createdBy: "Created by",
    lastSaved: "Last saved",
    revision: (revision: number) => `revision ${revision}`,
    version: "Version",
    current: "current",
    published: "Published",
    author: "Published by",
    migration: "recorded at the update to versions",
    metadata: "Metadata",
    noMetadata: "None.",
    nothing: "Nothing is published yet.",
  },
  fr: {
    reading: "Lecture des définitions…",
    info: "Informations sur les définitions affichées",
    name: "Nom",
    id: "Identifiant",
    start: "Point de départ",
    startedFrom: (version) => `Version ${version}`,
    fromNothing: "Aucun : brouillon parti de zéro",
    behind: (version) => `la version actuelle est la ${version}`,
    createdBy: "Créé par",
    lastSaved: "Dernier enregistrement",
    revision: (revision) => `révision ${revision}`,
    version: "Version",
    current: "actuelle",
    published: "Publiée le",
    author: "Publiée par",
    migration: "enregistrée lors du passage aux versions",
    metadata: "Métadonnées",
    noMetadata: "Aucune.",
    nothing: "Rien n'est encore publié.",
  },
});
