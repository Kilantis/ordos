import "./definitions-changes.css";
import { useId, useMemo, useState } from "react";
import { useNavigate, useSearch } from "@tanstack/react-router";
import type { ReactElement } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { Disclosure } from "../../../design-system/src/components/Disclosure";
import { definitionsVersion, getDraft } from "../api/api";
import type { Definitions } from "../api/api";
import type { ApiResult } from "../api/http";
import { Picker } from "../../../design-system/src/components/Picker";
import type { PickerOption } from "../../../design-system/src/components/Picker";
import { draftDescription, draftLabel } from "./definitions-drafts";
import { versionLabel } from "./definitions-versions";
import { errorMessage } from "../api/errors";
import { Note } from "../parts/note";
import { useApiQuery } from "../shell/queries";
import { ChangeBadge } from "./definitions-bar";
import { ProjectChanges } from "./definitions-project-changes";
import { AssetChanges } from "./definitions-asset-changes";
import { diffSections, hunks } from "./definitions-diff";
import type { DiffSection, NumberedLine } from "./definitions-diff";
import type { Change, DefinitionKind } from "./definitions-draft";
import type { DefinitionsView } from "./definitions-versions";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

// One side of a comparison: a draft, a published version, or nothing, against
// which every definition is added.
type Side = { draft: string } | { version: number } | undefined;

const nothing = "none";

function sideValue(side: Side): string {
  if (side === undefined) return nothing;
  return "draft" in side ? `d:${side.draft}` : `v${side.version}`;
}

function sideOf(value: string): Side {
  if (value.startsWith("d:")) return { draft: value.slice(2) };
  if (/^v\d+$/.test(value)) return { version: Number(value.slice(1)) };
  return undefined;
}

// What the definitions shown change by default: a draft against the version it
// started from, a published version against the one before it.
function defaultSides(view: DefinitionsView): [Side, Side] | undefined {
  if (view.choice === "draft" && view.draft)
    return [
      { draft: view.draft.id },
      view.draft.baseVersion ? { version: view.draft.baseVersion } : undefined,
    ];
  const number =
    typeof view.choice === "number" ? view.choice : view.version?.version;
  if (number === undefined) return undefined;
  return [
    { version: number },
    number > 1 ? { version: number - 1 } : undefined,
  ];
}

// The definitions of one side, read once: a published version never changes.
function useSide(
  side: Side,
  view: DefinitionsView,
): ApiResult<Definitions> | undefined {
  const draftId = side && "draft" in side ? side.draft : undefined;
  const number = side && "version" in side ? side.version : undefined;
  const shownDraft = draftId !== undefined && view.draft?.id === draftId;
  const draft = useApiQuery(
    ["draft", draftId],
    () => getDraft(draftId!),
    () => false,
    draftId === undefined || shownDraft,
  );
  const version = useApiQuery(
    ["definitions-version", number],
    () => definitionsVersion(number!),
    () => false,
    number === undefined,
  );
  if (side === undefined)
    return { ok: true, value: { workflows: {}, triggers: {} } };
  if (shownDraft)
    return { ok: true, value: definitionsOf(view.draft!.definitions) };
  if (draftId !== undefined) {
    if (draft === undefined || !draft.ok) return draft;
    return draft.value === undefined
      ? { ok: false, error: { code: "NOT_FOUND", message: "" } }
      : { ok: true, value: definitionsOf(draft.value.definitions) };
  }
  if (version === undefined || !version.ok) return version;
  return { ok: true, value: definitionsOf(version.value) };
}

// Compare two sets of definitions, each a draft or a published version; the
// definitions shown are compared with their default counterpart first.
export function DefinitionsChanges({
  view,
}: {
  view: DefinitionsView;
}): ReactElement {
  const text = useMessages(messages);
  const id = useId();
  const defaults = defaultSides(view);
  // The sides chosen are kept in the address, so the comparison can be shared.
  const search = useSearch({ strict: false }) as {
    compare?: string;
    against?: string;
  };
  const navigate = useNavigate();
  const later =
    search.compare !== undefined ? sideOf(search.compare) : defaults?.[0];
  const earlier =
    search.against !== undefined ? sideOf(search.against) : defaults?.[1];
  function setChosen([compare, against]: [Side, Side]): void {
    void navigate({
      to: ".",
      search: (previous: Record<string, unknown>) => ({
        ...previous,
        compare: sideValue(compare),
        against: sideValue(against),
      }),
      replace: true,
    } as never);
  }
  const after = useSide(later, view);
  const before = useSide(earlier, view);
  const options = sideOptions(view, [later, earlier], text);

  let body: ReactElement;
  let assets: ReactElement | null = null;
  if (later === undefined) body = <Note>{text.unavailable}</Note>;
  else if (sideValue(later) === sideValue(earlier))
    body = <Note>{text.same}</Note>;
  else {
    const failed = [after, before].find((answer) => answer && !answer.ok);
    body =
      failed && !failed.ok ? (
        <Note error>
          {failed.error.code === "NOT_FOUND"
            ? text.missing
            : errorMessage(failed.error)}
        </Note>
      ) : !after?.ok || !before?.ok ? (
        <Note>{text.reading}</Note>
      ) : (
        <>
          <Sections
            key={`${sideValue(later)}:${sideValue(earlier)}`}
            before={earlier === undefined ? undefined : before.value}
            after={after.value}
          />
          <ProjectChanges before={before.value} after={after.value} />
        </>
      );
    assets = (
      <AssetChanges
        key={`${sideValue(later)}:${sideValue(earlier)}`}
        before={earlier}
        after={later}
      />
    );
  }

  return (
    <div className="dc">
      <header className="dc-head">
        <div className="dc-sides">
          <h2>{text.compare}</h2>
          <Picker
            id={`${id}-compared`}
            aria-label={text.compareSide}
            value={sideValue(later)}
            options={options.filter((one) => one.value !== nothing)}
            onValueChange={(value) => setChosen([sideOf(value), earlier])}
          />
          <span>{text.with}</span>
          <Picker
            id={`${id}-with`}
            aria-label={text.withSide}
            value={sideValue(earlier)}
            options={options}
            onValueChange={(value) => setChosen([later, sideOf(value)])}
          />
        </div>
      </header>
      {body}
      {assets}
    </div>
  );
}

// The drafts, the listed published versions and nothing, with every side
// already chosen even when the lists do not contain it.
function sideOptions(
  view: DefinitionsView,
  sides: Side[],
  text: (typeof messages)["en"],
): PickerOption[] {
  const drafts = [...(view.drafts ?? [])];
  if (view.draft && !drafts.some((one) => one.id === view.draft!.id))
    drafts.unshift(view.draft);
  const options: PickerOption[] = drafts.map((draft) => ({
    value: `d:${draft.id}`,
    label: draftLabel(draft),
    description: draftDescription(draft, view.current),
    group: text.drafts,
  }));
  const versions = [...(view.versions?.items ?? [])];
  for (const side of sides)
    if (
      side &&
      "version" in side &&
      !versions.some((one) => one.version === side.version)
    )
      versions.push({
        version: side.version,
        publishedAt: "",
        author: "",
        metadata: {},
      });
  versions.sort((a, b) => b.version - a.version);
  options.push(
    ...versions.map((one) => ({
      value: `v${one.version}`,
      label: one.publishedAt
        ? versionLabel(one, one.version === view.current?.version)
        : `v${one.version}`,
      group: text.versions,
    })),
  );
  for (const side of sides)
    if (
      side &&
      "draft" in side &&
      !options.some((one) => one.value === `d:${side.draft}`)
    )
      options.unshift({
        value: `d:${side.draft}`,
        label: text.unknownDraft,
        group: text.drafts,
      });
  options.push({ value: nothing, label: text.nothing, group: text.versions });
  return options;
}

function definitionsOf(value: Definitions): Definitions {
  return {
    workflows: value.workflows,
    triggers: value.triggers,
    ...(value.elements ? { elements: value.elements } : {}),
    ...(value.variables ? { variables: value.variables } : {}),
    ...(value.experiments ? { experiments: value.experiments } : {}),
    ...(value.prompts ? { prompts: value.prompts } : {}),
    ...(value.context !== undefined ? { context: value.context } : {}),
  };
}

function Sections({
  before,
  after,
}: {
  before: Definitions | undefined;
  after: Definitions;
}): ReactElement {
  const text = useMessages(messages);
  // The definitions come from the query cache: their parts keep their identity.
  const sections = useMemo(
    () => diffSections(before, after),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [before?.workflows, before?.triggers, after.workflows, after.triggers],
  );
  const [open, setOpen] = useState<Record<string, boolean>>({});
  // Few sections start open; many start folded to keep the page scannable.
  const initiallyOpen = sections.length <= 8;
  const isOpen = (section: DiffSection) => open[key(section)] ?? initiallyOpen;
  if (sections.length === 0) return <Note>{text.none}</Note>;
  return (
    <>
      <div className="dc-tools">
        <p className="dc-summary">
          {(["workflows", "triggers"] as const)
            .map((kind) => text.summary(kind, counts(sections, kind)))
            .filter(Boolean)
            .join(" ")}
        </p>
        <Button
          variant="quiet"
          onClick={() =>
            setOpen(Object.fromEntries(sections.map((one) => [key(one), true])))
          }
        >
          {text.expandAll}
        </Button>
        <Button
          variant="quiet"
          onClick={() =>
            setOpen(
              Object.fromEntries(sections.map((one) => [key(one), false])),
            )
          }
        >
          {text.collapseAll}
        </Button>
      </div>
      {(["workflows", "triggers"] as const).map((kind) => {
        const ofKind = sections.filter((section) => section.kind === kind);
        if (ofKind.length === 0) return null;
        return (
          <section key={kind} className="dc-kind" aria-label={text.kind(kind)}>
            <h3>{text.kind(kind)}</h3>
            {ofKind.map((section) => (
              <div
                key={key(section)}
                className="dc-section"
                data-change={section.change}
              >
                <Disclosure
                  open={isOpen(section)}
                  onOpenChange={(next) =>
                    setOpen((all) => ({ ...all, [key(section)]: next }))
                  }
                  title={
                    <span className="dc-section__title">
                      <span className="dc-section__name">{section.name}</span>
                      <ChangeBadge change={section.change} kind={kind} />
                      <span className="dc-section__count">
                        <span className="dc-plus">+{section.added}</span>{" "}
                        <span className="dc-minus">−{section.removed}</span>
                      </span>
                    </span>
                  }
                >
                  {section.lines === undefined ? (
                    <Note>{text.tooLarge}</Note>
                  ) : section.added + section.removed === 0 ? (
                    <Note>{text.sameYaml}</Note>
                  ) : (
                    <DiffLines lines={section.lines} />
                  )}
                </Disclosure>
              </div>
            ))}
          </section>
        );
      })}
    </>
  );
}

function key(section: DiffSection): string {
  return `${section.kind}:${section.name}`;
}

function counts(
  sections: DiffSection[],
  kind: DefinitionKind,
): Record<Change, number> {
  const count = (change: Change) =>
    sections.filter((one) => one.kind === kind && one.change === change).length;
  return {
    added: count("added"),
    modified: count("modified"),
    removed: count("removed"),
  };
}

const markers: Record<NumberedLine["type"], string> = {
  add: "+",
  remove: "−",
  context: " ",
};

// The YAML lines with their numbers before and after; long unchanged runs are
// folded until asked for.
function DiffLines({ lines }: { lines: NumberedLine[] }): ReactElement {
  const text = useMessages(messages);
  const parts = useMemo(() => hunks(lines), [lines]);
  const [unfolded, setUnfolded] = useState<Set<number>>(new Set());
  return (
    <div className="dc-code" role="group" aria-label={text.differences}>
      {parts.map((part, at) =>
        part.type === "unchanged" && !unfolded.has(at) ? (
          <button
            key={at}
            type="button"
            className="dc-fold"
            onClick={() => setUnfolded(new Set(unfolded).add(at))}
          >
            {text.unfold(part.lines.length)}
          </button>
        ) : (
          part.lines.map((line, index) => (
            <div
              key={`${at}:${index}`}
              className={`dc-line dc-line--${line.type}`}
            >
              <span className="dc-number" aria-hidden="true">
                {line.before ?? ""}
              </span>
              <span className="dc-number" aria-hidden="true">
                {line.after ?? ""}
              </span>
              <span className="dc-marker">{markers[line.type]}</span>
              <span className="dc-text">{line.text}</span>
            </div>
          ))
        ),
      )}
    </div>
  );
}

const messages = defineMessages({
  en: {
    title: "Comparison",
    compare: "Compare",
    with: "with",
    compareSide: "Definitions compared",
    withSide: "Compared with",
    drafts: "Drafts",
    versions: "Published versions",
    nothing: "Nothing: every definition is added",
    unknownDraft: "Draft",
    same: "Choose two different sides to compare.",
    missing: "This draft no longer exists.",
    unavailable:
      "No comparison is available for the definitions shown. Choose a draft or a version.",
    reading: "Reading the versions…",
    none: "No workflow or endpoint changed.",
    summary: (kind: DefinitionKind, count: Record<Change, number>): string => {
      const parts = [
        count.modified > 0 && `${count.modified} modified`,
        count.added > 0 && `${count.added} added`,
        count.removed > 0 && `${count.removed} deleted`,
      ].filter(Boolean);
      return parts.length === 0
        ? ""
        : `${kind === "workflows" ? "Workflows" : "Endpoints"}: ${parts.join(", ")}.`;
    },
    expandAll: "Expand all",
    collapseAll: "Collapse all",
    kind: (kind: DefinitionKind): string =>
      kind === "workflows" ? "Workflows" : "Endpoints",
    tooLarge: "This definition is too large to compare line by line.",
    sameYaml:
      "The definitions differ, but their YAML is the same: the difference is in fields the editor does not show.",
    differences:
      "YAML differences: added lines start with a plus sign, removed lines with a minus sign",
    unfold: (count: number) =>
      `Show ${count} unchanged ${count === 1 ? "line" : "lines"}`,
  },
  fr: {
    title: "Comparaison",
    compare: "Comparer",
    with: "avec",
    compareSide: "Définitions comparées",
    withSide: "Comparées avec",
    drafts: "Brouillons",
    versions: "Versions publiées",
    nothing: "Rien : toutes les définitions sont ajoutées",
    unknownDraft: "Brouillon",
    same: "Choisissez deux côtés différents à comparer.",
    missing: "Ce brouillon n'existe plus.",
    unavailable:
      "Aucune comparaison n'est disponible pour les définitions affichées. Choisissez un brouillon ou une version.",
    reading: "Lecture des versions…",
    none: "Aucun workflow ni aucun endpoint n'a changé.",
    summary: (kind, count) => {
      const parts = [
              count.modified > 0 &&
                `${count.modified} ${count.modified === 1 ? "modifié" : "modifiés"}`,
              count.added > 0 &&
                `${count.added} ${count.added === 1 ? "ajouté" : "ajoutés"}`,
              count.removed > 0 &&
                `${count.removed} ${count.removed === 1 ? "supprimé" : "supprimés"}`,
            ];
      const shown = parts.filter(Boolean);
      return shown.length === 0
        ? ""
        : `${kind === "workflows" ? "Workflows" : "Endpoints"} : ${shown.join(", ")}.`;
    },
    expandAll: "Tout déplier",
    collapseAll: "Tout replier",
    kind: (kind) => (kind === "workflows" ? "Workflows" : "Endpoints"),
    tooLarge:
      "Cette définition est trop volumineuse pour être comparée ligne à ligne.",
    sameYaml:
      "Les définitions diffèrent, mais leur YAML est identique : la différence porte sur des champs que l'éditeur n'affiche pas.",
    differences:
      "Différences du YAML : les lignes ajoutées commencent par un signe plus, les lignes retirées par un signe moins",
    unfold: (count) =>
      `Afficher ${count} ${count <= 1 ? "ligne inchangée" : "lignes inchangées"}`,
  },
});
