import { Link } from "@tanstack/react-router";
import type { ReactElement } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { apiUrl } from "../api/http";
import {
  draftAssets,
  filePage,
  versionAssets,
  type FileSet,
} from "../api/files";
import type { OperationId } from "../api/contract";
import { useApiQuery } from "../shell/queries";
import { useAllowed } from "../shell/permissions";
import { PageActionsSlot } from "../shell/actions";
import { useRegisteredEditor } from "./definitions-actions";
import type { Definitions } from "../api/api";
import { versionSearch } from "./definitions-versions";
import type { DefinitionsView, VersionParam } from "./definitions-versions";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./definitions-tabs.css";

export type DefinitionsTab =
  "workflows" | "endpoints" | "assets" | "info" | "variables" | "prompts";

// The assets that go with the definitions shown: the draft's while it is
// edited, otherwise those of the published version shown.
export function assetsTarget(
  view: DefinitionsView,
): { draft: string } | { version: number } | undefined {
  if (view.choice === "draft")
    return view.draft ? { draft: view.draft.id } : undefined;
  const number =
    typeof view.choice === "number"
      ? view.choice
      : (view.version?.version ?? view.current?.version);
  return number === undefined ? undefined : { version: number };
}

export const assetFiles = (
  target: { draft: string } | { version: number },
): FileSet =>
  "draft" in target ? draftAssets(target.draft) : versionAssets(target.version);

// Address of the pack of the definitions shown, with their assets; with
// `assets`, of their assets alone, under its prefix when it has one.
export function exportUrl(
  target: { draft: string } | { version: number },
  assets?: { prefix?: string },
): string {
  const path =
    "draft" in target
      ? `/definitions/drafts/${encodeURIComponent(target.draft)}:export`
      : `/definitions/versions/${target.version}:export`;
  if (!assets) return apiUrl(path);
  const query = new URLSearchParams({ assetsOnly: "true" });
  if (assets.prefix) query.set("prefix", assets.prefix);
  return `${apiUrl(path)}?${query}`;
}

const countLimit = 1000;

// The permission to read the assets of the draft or of a version.
export function assetsListOperation(
  target: { draft: string } | { version: number },
): OperationId {
  return "draft" in target ? "list-draft-assets" : "list-version-assets";
}

// The number of asset files, or a lower bound past one listing page. A
// listing sorted by size lists every key, not the top-level folders.
function useAssetCount(
  target: { draft: string } | { version: number } | undefined,
): string | undefined {
  const can = useAllowed();
  const allowed =
    target !== undefined && can(assetsListOperation(target)) === true;
  const answer = useApiQuery(
    ["files", "count", target],
    () =>
      filePage(assetFiles(target!), { orderBy: "size" }, undefined, countLimit),
    () => false,
    !allowed,
  );
  if (!answer?.ok) return undefined;
  const { items, nextPageToken } = answer.value;
  return nextPageToken ? `${countLimit}+` : String(items.length);
}

// The views of the definitions shown, each at its own address, which keeps
// the version, then the bar of the view shown. A page showing one object,
// such as a workflow, has only the bar.
export function DefinitionsTabs({
  tab,
  version,
  view,
  shown,
}: {
  tab: DefinitionsTab;
  version?: VersionParam;
  view: DefinitionsView;
  shown?: Definitions;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed();
  const assets = useAssetCount(assetsTarget(view));
  const canListAssets =
    view.choice === "draft"
      ? can("list-draft-assets")
      : view.choice === "current"
        ? can("list-version-assets", "list-definitions-versions")
        : can("list-version-assets");
  const search = versionSearch(version);
  const count = (n: number | string | undefined) =>
    n === undefined ? null : (
      <span className="definitions-tabs__count">{n}</span>
    );
  const link = (
    to:
      | "/workflows"
      | "/hook-triggers"
      | "/definition-assets"
      | "/definition-info"
      | "/definition-variables"
      | "/definition-prompts",
    key: DefinitionsTab,
    label: string,
    n?: number | string,
  ) => (
    <Link
      to={to}
      search={to === "/workflows" ? { workflow: "", ...search } : search}
      className="definitions-tabs__tab"
      aria-current={tab === key ? "page" : undefined}
    >
      {label}
      {count(n)}
    </Link>
  );
  return (
    <>
      <nav className="definitions-tabs" aria-label={text.label}>
        <div className="definitions-tabs__list">
          {link(
            "/workflows",
            "workflows",
            text.workflows,
            shown && Object.keys(shown.workflows).length,
          )}
          {link(
            "/hook-triggers",
            "endpoints",
            text.endpoints,
            shown && Object.keys(shown.triggers).length,
          )}
          {canListAssets &&
            link("/definition-assets", "assets", text.assets, assets)}
          {link(
            "/definition-variables",
            "variables",
            text.variables,
            shown && Object.keys(shown.variables ?? {}).length,
          )}
          {link(
            "/definition-prompts",
            "prompts",
            text.prompts,
            shown && Object.keys(shown.prompts ?? {}).length,
          )}
          {link("/definition-info", "info", text.info)}
        </div>
      </nav>
      <DefinitionsTabBar />
    </>
  );
}

// The actions of the view shown: its own on the left, and on the right the
// form or YAML of an editor that has one. The section bar saves a draft's
// edits. The bar is hidden while it holds nothing.
export function DefinitionsTabBar({
  flush = false,
}: {
  // Without its rule below, for a page whose own line follows it.
  flush?: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const editor = useRegisteredEditor();
  const yaml = editor?.yaml;
  return (
    <div
      className={
        flush
          ? "definitions-tab-bar definitions-tab-bar--flush"
          : "definitions-tab-bar"
      }
    >
      <PageActionsSlot className="ds-page-actions definitions-tab-bar__own" />
      {yaml && (
        <div className="definitions-tab-bar__common">
          <div
            className="definitions-tab-bar__display"
            role="group"
            aria-label={text.display}
          >
            <Button
              variant="quiet"
              aria-pressed={!yaml.shown}
              onClick={() => yaml.show(false)}
            >
              {text.form}
            </Button>
            <Button
              variant="quiet"
              aria-pressed={yaml.shown}
              disabled={!yaml.available}
              title={yaml.available ? undefined : text.noYaml}
              onClick={() => yaml.show(true)}
            >
              YAML
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}

const messages = defineMessages({
  en: {
    label: "Parts of the definitions",
    workflows: "Workflows",
    endpoints: "Endpoints",
    assets: "Assets",
    info: "Info",
    variables: "Variables",
    prompts: "Prompts",
    display: "Display",
    form: "Form",
    noYaml: "YAML is unavailable for this selection. Correct any form errors first.",
    cancel: "Cancel",
    save: "Save to draft",
  },
  fr: {
    label: "Parties des définitions",
    workflows: "Workflows",
    endpoints: "Endpoints",
    assets: "Assets",
    info: "Infos",
    variables: "Variables",
    prompts: "Prompts",
    display: "Affichage",
    form: "Formulaire",
    noYaml: "YAML indisponible pour cette sélection. Corrigez les éventuelles erreurs du formulaire.",
    cancel: "Annuler",
    save: "Enregistrer",
  },
});
