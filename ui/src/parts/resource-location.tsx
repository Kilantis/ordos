import { useState } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { Picker } from "../../../design-system/src/components/Picker";
import { elementPage, runPage } from "../api/api";
import type { ObjectLocation } from "../api/objects";
import { useApiQuery } from "../shell/queries";
import { useAllowed } from "../shell/permissions";
import {
  useWorkflowNames,
  workflowChoice,
  workflowTitle,
} from "../shell/workflow-names";
import { Pagination, usePageCursor } from "./pagination";
import { errorMessage } from "../api/errors";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { stateName } from "./pill";
import "./resource-location.css";

type Resource = "objects" | "knowledge" | "memories";
export function locationReady(value: ObjectLocation) {
  return value.scope === "element"
    ? !!(value.elementType && value.elementId)
    : value.scope === "run"
      ? !!value.runId
      : value.scope === "workflow"
        ? !!value.workflowId
        : true;
}
export function locationLabel(value: ObjectLocation) {
  const text = messages[currentLanguage()];
  if (!value.scope) return text.allScopes;
  if (value.scope === "element" && !locationReady(value))
    return text.chooseElement;
  if (value.scope === "run" && !locationReady(value)) return text.chooseRun;
  if (value.scope === "workflow" && !locationReady(value))
    return text.chooseWorkflow;
  if (value.scope === "element")
    return `${text.element} · ${value.elementType || text.type}/${value.elementId || text.selectOwner}`;
  if (value.scope === "run")
    return `${text.run} · ${value.runId || text.selectRun}`;
  if (value.scope === "workflow")
    return `${text.workflow} · ${value.workflowId}`;
  return text[value.scope];
}
export function ResourceLocation({
  resource,
  value,
  onChange,
  allowAll = resource !== "objects",
}: {
  resource: Resource;
  allowAll?: boolean;
  value: ObjectLocation;
  onChange: (value: ObjectLocation) => void;
}) {
  const text = useMessages(messages);
  const isObjects = resource === "objects";
  const scope = value.scope ?? (isObjects && !allowAll ? "project" : "all");
  const owner = ["element", "run", "workflow"].includes(scope);
  const [choosing, setChoosing] = useState(false);
  return (
    <section className="resource-location" aria-label={text.location}>
      <div className="resource-location__current">
        <div className="resource-location__scope">
          <label htmlFor="resource-scope">{text.scope}</label>
          <Picker
            id="resource-scope"
            value={scope}
            options={[
              ...(allowAll ? [{ value: "all", label: text.allScopes }] : []),
              { value: "project", label: text.project },
              ...(isObjects ? [{ value: "assets", label: text.assets }] : []),
              { value: "element", label: text.element },
              // Run and workflow storage holds objects only.
              ...(isObjects
                ? [
                    { value: "run", label: text.run },
                    { value: "workflow", label: text.workflow },
                  ]
                : []),
            ]}
            onValueChange={(next) => {
              setChoosing(false);
              onChange({
                scope:
                  next === "all"
                    ? undefined
                    : (next as ObjectLocation["scope"]),
              });
            }}
          />
        </div>
        {owner && (
          <p
            className="resource-location__path"
            aria-label={text.currentLocation}
          >
            {locationLabel({
              ...value,
              scope:
                isObjects && !allowAll
                  ? (value.scope ?? "project")
                  : value.scope,
            })}
          </p>
        )}
        {owner && locationReady(value) && (
          <Button
            variant="quiet"
            onClick={() => setChoosing(!choosing)}
            aria-expanded={choosing || !locationReady(value)}
          >
            {text.changeOwner}
          </Button>
        )}
      </div>
      {owner &&
        (choosing || !locationReady(value)) &&
        (scope === "workflow" ? (
          <WorkflowPicker
            value={value}
            onChange={(next) => {
              setChoosing(false);
              onChange(next);
            }}
          />
        ) : (
          <OwnerPicker
            key={scope}
            resource={resource}
            value={value}
            onChange={(next) => {
              setChoosing(false);
              onChange(next);
            }}
          />
        ))}
    </section>
  );
}

// The published workflows, by name; a workflow no longer published can still
// be opened by its ID.
function WorkflowPicker({
  value,
  onChange,
}: {
  value: ObjectLocation;
  onChange: (value: ObjectLocation) => void;
}) {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  const [id, setId] = useState(value.workflowId ?? "");
  const select = (workflowId: string) =>
    onChange({ scope: "workflow", workflowId });
  const ids = [...names.keys()].sort((a, b) =>
    workflowTitle(a, names).localeCompare(workflowTitle(b, names)),
  );
  return (
    <div className="resource-location__owners">
      <p className="resource-location__help">{text.chooseFromWorkflows}</p>
      {ids.length === 0 ? (
        <p>{text.noWorkflows}</p>
      ) : (
        <ul>
          {ids.map((one) => (
            <li key={one}>
              <button type="button" onClick={() => select(one)}>
                {workflowChoice(one, names)}
              </button>
            </li>
          ))}
        </ul>
      )}
      <details className="resource-location__direct">
        <summary>{text.enterId}</summary>
        <form
          className="resource-location__manual"
          onSubmit={(event) => {
            event.preventDefault();
            select(id.trim());
          }}
        >
          <label>
            {text.workflowId}
            <input
              required
              value={id}
              onChange={(e) => setId(e.target.value)}
            />
          </label>
          <Button type="submit" variant="outline" disabled={!id.trim()}>
            {text.open}
          </Button>
        </form>
      </details>
    </div>
  );
}
function OwnerPicker({
  resource,
  value,
  onChange,
}: {
  resource: Resource;
  value: ObjectLocation;
  onChange: (value: ObjectLocation) => void;
}) {
  const text = useMessages(messages);
  const can = useAllowed();
  const names = useWorkflowNames();
  const element = value.scope === "element";
  const [type, setType] = useState(value.elementType ?? "");
  const [id, setId] = useState((element ? value.elementId : value.runId) ?? "");
  const [query, setQuery] = useState("");
  const position = usePageCursor(`${value.scope}:${query}`, 20);
  const elements = useApiQuery(
    ["resource-owners", "elements", query, position.cursor, position.limit],
    () => elementPage(query, position),
    () => false,
    !element || !can("query-elements"),
  );
  const runs = useApiQuery(
    ["resource-owners", "runs", position.cursor, position.limit],
    () => runPage({}, position),
    () => false,
    element || !can("list-runs"),
  );
  const answer = element ? elements : runs;
  function select(ownerId: string, ownerType?: string) {
    onChange({
      scope: value.scope,
      ...(element
        ? { elementType: ownerType, elementId: ownerId }
        : { runId: ownerId }),
    });
  }
  return (
    <div className="resource-location__owners">
      {
        <>
          <p className="resource-location__help">
            {!element
              ? text.chooseFromRuns
              : resource === "objects"
                ? text.chooseFromObjectElements
                : text.chooseFromElements}
          </p>
          {!can(element ? "query-elements" : "list-runs") ? (
            <p className="resource-location__help">{text.noBrowsing}</p>
          ) : (
            <>
              {element && (
                <label className="resource-location__search">
                  {text.findElement}
                  <input
                    type="search"
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                    placeholder={text.typeOrId}
                  />
                </label>
              )}
              {!answer && <p>{text.loading}</p>}
              {answer && !answer.ok && (
                <p role="alert">{errorMessage(answer.error)}</p>
              )}
              {elements?.ok && element && (
                <ul>
                  {elements.value.items.map((item) => (
                    <li key={`${item.type}/${item.id}`}>
                      <button
                        type="button"
                        onClick={() => select(item.id, item.type)}
                      >
                        {item.type}/{item.id}
                        <span>{text.runCount(item.runs)}</span>
                      </button>
                    </li>
                  ))}
                </ul>
              )}
              {runs?.ok && !element && (
                <ul>
                  {runs.value.runs.map((item) => (
                    <li key={item.id}>
                      <button type="button" onClick={() => select(item.id)}>
                        {item.id}
                        <span>
                          {workflowTitle(item.workflow.id, names)} ·{" "}
                          {stateName(item.state)}
                        </span>
                      </button>
                    </li>
                  ))}
                </ul>
              )}
              {answer?.ok && (
                <Pagination
                  position={position}
                  next={answer.value.next}
                  label={text.ownerPages}
                  rowCount={
                    element && elements?.ok
                      ? elements.value.items.length
                      : runs?.ok
                        ? runs.value.runs.length
                        : 0
                  }
                />
              )}
            </>
          )}
        </>
      }
      <details className="resource-location__direct">
        <summary>{text.enterId}</summary>
        <form
          className="resource-location__manual"
          onSubmit={(event) => {
            event.preventDefault();
            select(id.trim(), type.trim());
          }}
        >
          {element && (
            <label>
              {text.elementType}
              <input
                required
                value={type}
                onChange={(e) => setType(e.target.value)}
              />
            </label>
          )}
          <label>
            {element ? text.elementId : text.runId}
            <input
              required
              value={id}
              onChange={(e) => setId(e.target.value)}
            />
          </label>
          <Button
            type="submit"
            variant="outline"
            disabled={!id.trim() || (element && !type.trim())}
          >
            {text.open}
          </Button>
        </form>
      </details>
    </div>
  );
}

const messages = defineMessages({
  en: {
    allScopes: "All scopes",
    chooseElement: "Choose an element",
    chooseRun: "Choose a run",
    chooseWorkflow: "Choose a workflow",
    element: "Element",
    run: "Run",
    workflow: "Workflow",
    type: "type",
    selectOwner: "select an owner",
    selectRun: "select a run",
    project: "Project",
    assets: "Assets",
    location: "Resource location",
    objects: "Objects",
    knowledge: "Knowledge",
    memories: "Memories",
    scope: "Scope",
    currentLocation: "Current location",
    changeOwner: "Change owner",
    chooseFromElements:
      "Choose from elements with workflow runs, or use Enter an ID.",
    chooseFromObjectElements:
      "Choose from elements with workflow runs, or use Enter an ID. Object locations without runs may still contain files.",
    chooseFromRuns:
      "Choose from workflow runs, or use Enter an ID. Object locations without runs may still contain files.",
    noBrowsing:
      "Browsing is unavailable with your permissions. Enter an identity to continue.",
    findElement: "Find an element",
    typeOrId: "Type or ID",
    loading: "Loading owners…",
    runCount: (count: number) => `${count} ${count === 1 ? "run" : "runs"}`,
    ownerPages: "Owner pages",
    enterId: "Enter an ID",
    elementType: "Element type",
    elementId: "Element ID",
    runId: "Run ID",
    workflowId: "Workflow ID",
    chooseFromWorkflows:
      "Choose a published workflow, or use Enter an ID for a workflow no longer published. Its storage is shared by all its runs.",
    noWorkflows: "No workflow is published.",
    open: "Open location",
  },
  fr: {
    allScopes: "Toutes les portées",
    chooseElement: "Choisissez un élément",
    chooseRun: "Choisissez un run",
    chooseWorkflow: "Choisissez un workflow",
    element: "Élément",
    run: "Run",
    workflow: "Workflow",
    type: "type",
    selectOwner: "sélectionnez un propriétaire",
    selectRun: "sélectionnez un run",
    project: "Projet",
    assets: "Assets",
    location: "Emplacement de la ressource",
    objects: "Objets",
    knowledge: "Connaissances",
    memories: "Mémoires",
    scope: "Portée",
    currentLocation: "Emplacement actuel",
    changeOwner: "Changer de propriétaire",
    chooseFromElements:
      "Choisissez parmi les éléments ayant des runs de workflow, ou utilisez Saisir un ID.",
    chooseFromObjectElements:
      "Choisissez parmi les éléments ayant des runs de workflow, ou utilisez Saisir un ID. Les emplacements d'objets sans run peuvent quand même contenir des fichiers.",
    chooseFromRuns:
      "Choisissez parmi les runs de workflow, ou utilisez Saisir un ID. Les emplacements d'objets sans run peuvent quand même contenir des fichiers.",
    noBrowsing:
      "La consultation n'est pas disponible avec vos permissions. Saisissez un identifiant pour continuer.",
    findElement: "Rechercher un élément",
    typeOrId: "Type ou ID",
    loading: "Chargement des propriétaires…",
    runCount: (count) => `${count} ${count <= 1 ? "run" : "runs"}`,
    ownerPages: "Pages des propriétaires",
    enterId: "Saisir un ID",
    elementType: "Type d'élément",
    elementId: "ID de l'élément",
    runId: "ID du run",
    workflowId: "ID du workflow",
    chooseFromWorkflows:
      "Choisissez un workflow publié, ou utilisez Saisir un ID pour un workflow qui n'est plus publié. Son stockage est partagé par tous ses runs.",
    noWorkflows: "Aucun workflow n'est publié.",
    open: "Ouvrir l'emplacement",
  },
});
