import { useContext } from "react";
import { ReadOnlyContext } from "../parts/read-only";
import { Checkbox } from "../../../design-system/src/components/Checkbox";
import { Button } from "../../../design-system/src/components/Button";
import type { JobAccess } from "./workflow-draft";
import "./job-access.css";
import { Text } from "../parts/field";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

type Resource = "objects" | "memory" | "knowledge";
type ResourceScopes = NonNullable<JobAccess["write"]>;
type Scope = NonNullable<ResourceScopes["objects"]>[number];
const objectNested: Scope[] = ["project", "element", "run"];
// The storage of the job's workflow: offered for objects, never granted by
// default.
const workflowScope: Scope = "workflow";
const objectReads: Scope[] = [...objectNested, "input", "assets"];
// Memories and knowledge live in the project or an element only.
const entryScopes: Scope[] = ["project", "element"];

// The scopes a job may declare for a resource and operation.
export function allowedScopes(
  resource: Resource,
  operation: "read" | "write",
  canOutput: boolean,
): Scope[] {
  if (resource !== "objects") return entryScopes;
  return operation === "read"
    ? [...objectReads, workflowScope]
    : [
        ...objectNested,
        workflowScope,
        ...(canOutput ? ["output" as Scope] : []),
      ];
}

// The scopes a job receives when it declares nothing for a resource and
// operation; an explicit empty list grants none.
export function defaultScopes(
  resource: Resource,
  operation: "read" | "write",
): Scope[] {
  switch (resource) {
    case "objects":
      return operation === "read" ? objectReads : [];
    case "memory":
      return operation === "read" ? entryScopes : ["element"];
    case "knowledge":
      return operation === "read" ? ["project"] : [];
  }
}

export function JobAccessEditor({
  access,
  canOutput,
  change,
  inherited = {},
}: {
  access: JobAccess;
  inherited?: JobAccess;
  canOutput: boolean;
  change: (access: JobAccess) => void;
}) {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  function set(
    resource: Resource,
    operation: "read" | "write",
    scopes: Scope[] | undefined,
  ) {
    const permissions: ResourceScopes = { ...access[operation] };
    if (scopes === undefined) delete permissions[resource];
    else permissions[resource] = scopes;
    const next = { ...access };
    if (Object.keys(permissions).length) next[operation] = permissions;
    else delete next[operation];
    change(next);
  }
  return (
    <div className="job-access">
      <p>{text.intro}</p>
      {(["objects", "memory", "knowledge"] as const).map((resource) => {
        const title = text[resource];
        return (
          <fieldset key={resource} className="job-access-resource">
            <legend>{title}</legend>
            {(["read", "write"] as const).map((operation) => {
              const allowed = allowedScopes(resource, operation, canOutput);
              const defaults =
                inherited[operation]?.[resource] ??
                defaultScopes(resource, operation);
              const configured = access[operation]?.[resource];
              const effective = configured ?? defaults;
              const choices = [...new Set([...allowed, ...effective])];
              return (
                <div className="job-access-operation" key={operation}>
                  <label className="job-access-mode">
                    <span>{operation === "read" ? text.read : text.write}</span>
                    <select
                      aria-label={text.mode(title, operation)}
                      disabled={readOnly}
                      value={configured === undefined ? "default" : "custom"}
                      onChange={(event) =>
                        set(
                          resource,
                          operation,
                          event.target.value === "default"
                            ? undefined
                            : [...defaults],
                        )
                      }
                    >
                      <option value="default">{text.inherited}</option>
                      <option value="custom">{text.customScopes}</option>
                    </select>
                  </label>
                  <div
                    className="job-access-scopes"
                    role="group"
                    aria-label={text.scopes(title, operation)}
                  >
                    {choices.map((scope) => (
                      <Checkbox
                        key={scope}
                        aria-label={text.scope(title, operation, scope)}
                        checked={effective.includes(scope)}
                        disabled={readOnly || configured === undefined}
                        onChange={(event) =>
                          set(
                            resource,
                            operation,
                            event.target.checked
                              ? [...effective, scope]
                              : effective.filter((one) => one !== scope),
                          )
                        }
                        label={
                          <>
                            <span>
                              {scope}
                              {!allowed.includes(scope) ? text.notAllowed : ""}
                            </span>
                          </>
                        }
                      />
                    ))}
                  </div>
                  {!effective.length && (
                    <span className="job-access-denied">
                      {text.noAccess(operation)}
                    </span>
                  )}
                </div>
              );
            })}
            {resource === "objects" && <small>{text.outputHint}</small>}
          </fieldset>
        );
      })}
      {(["secrets", "variables"] as const).map((kind) => {
        const values = access.read?.[kind] ?? inherited.read?.[kind] ?? [];
        const label = kind === "secrets" ? text.secrets : text.variables;
        const singular = kind === "secrets" ? text.secret : text.variable;
        return (
          <fieldset
            key={kind}
            className="job-access-resource"
            disabled={readOnly}
          >
            <legend>{label}</legend>
            <p>{text.retrieval}</p>
            <label className="job-access-mode">
              <span>{text.read}</span>
              <select
                aria-label={text.readMode(label)}
                value={access.read?.[kind] === undefined ? "default" : "custom"}
                onChange={(event) => {
                  const read = { ...access.read };
                  if (event.target.value === "default") delete read[kind];
                  else read[kind] = [...values];
                  change({ ...access, read });
                }}
              >
                <option value="default">{text.inherited}</option>
                <option value="custom">{text.customNames(kind)}</option>
              </select>
            </label>
            <fieldset
              className="job-access-names"
              disabled={access.read?.[kind] === undefined}
            >
              {values.map((name, at) => (
                <div className="job-access-operation" key={at}>
                  <Text
                    label={`${singular} ${at + 1}`}
                    width="medium"
                    value={name}
                    set={(value) =>
                      change({
                        ...access,
                        read: {
                          ...access.read,
                          [kind]: values.map((one, index) =>
                            index === at ? value : one,
                          ),
                        },
                      })
                    }
                  />
                  {!readOnly && (
                    <Button
                      type="button"
                      variant="outline"
                      onClick={() =>
                        change({
                          ...access,
                          read: {
                            ...access.read,
                            [kind]: values.filter((_, index) => index !== at),
                          },
                        })
                      }
                    >
                      {text.removeName(kind, at + 1)}
                    </Button>
                  )}
                </div>
              ))}
            </fieldset>
            {!readOnly && (
              <Button
                type="button"
                variant="outline"
                onClick={() =>
                  change({
                    ...access,
                    read: { ...access.read, [kind]: [...values, ""] },
                  })
                }
              >
                {text.addName(kind)}
              </Button>
            )}
          </fieldset>
        );
      })}
    </div>
  );
}

const messages = defineMessages({
  en: {
    intro:
      "Element and run mean this job’s element and run. Memory and knowledge use the project and element scopes only. Workflow object storage is shared across its runs and needs an explicit grant. workflow/assets/ contains read-only assets from the run’s version. Custom scopes replace inherited scopes; an empty selection denies access.",
    objects: "Objects",
    memory: "Memory",
    knowledge: "Knowledge",
    read: "Read",
    write: "Write",
    mode: (title: string, operation: "read" | "write") =>
      `${title} ${operation} mode`,
    inherited: "Inherited / default",
    customScopes: "Custom scopes",
    scopes: (title: string, operation: "read" | "write") =>
      `${title} ${operation} scopes`,
    scope: (title: string, operation: "read" | "write", scope: string) =>
      `${title} ${operation} ${scope}`,
    notAllowed: " (not allowed)",
    noAccess: (operation: "read" | "write") => `No ${operation} access`,
    outputHint: "Only after, or the sole job without after, can write output.",
    secrets: "Secrets",
    variables: "Variables",
    secret: "Secret",
    variable: "Variable",
    retrieval: "Allow retrieval on request. Injected values are also allowed.",
    readMode: (label: string) => `${label} read mode`,
    customNames: (kind: "secrets" | "variables") => `Custom ${kind}`,
    removeName: (kind: "secrets" | "variables", n: number) =>
      kind === "secrets" ? `Remove secret ${n}` : `Remove variable ${n}`,
    addName: (kind: "secrets" | "variables"): string =>
      kind === "secrets" ? "Add secret" : "Add variable",
  },
  fr: {
    intro:
      "Element et run désignent ceux de ce job. La mémoire et les connaissances utilisent uniquement les portées project et element. Le stockage d'objets workflow est partagé entre ses runs et exige une permission explicite. workflow/assets/ contient les assets de la version du run, en lecture seule. Les portées personnalisées remplacent les portées héritées ; une sélection vide refuse l'accès.",
    objects: "Objets",
    memory: "Mémoire",
    knowledge: "Connaissances",
    read: "Lecture",
    write: "Écriture",
    mode: (title, operation) =>
      `${title} : mode ${operation === "read" ? "lecture" : "écriture"}`,
    inherited: "Hérité / par défaut",
    customScopes: "Portées personnalisées",
    scopes: (title, operation) =>
      `${title} : portées en ${operation === "read" ? "lecture" : "écriture"}`,
    scope: (title, operation, scope) =>
      `${title} : ${operation === "read" ? "lecture" : "écriture"} ${scope}`,
    notAllowed: " (non autorisée)",
    noAccess: (operation) =>
      operation === "read"
        ? "Aucun accès en lecture"
        : "Aucun accès en écriture",
    outputHint:
      "Seul le job « Après » peut écrire la sortie. En son absence, l'étape doit contenir un seul job pour qu'il puisse écrire la sortie.",
    secrets: "Secrets",
    variables: "Variables",
    secret: "Secret",
    variable: "Variable",
    retrieval:
      "Autoriser la récupération à la demande. Les valeurs injectées sont aussi autorisées.",
    readMode: (label) => `${label} : mode lecture`,
    customNames: (kind) =>
      kind === "secrets" ? "Secrets personnalisés" : "Variables personnalisées",
    removeName: (kind, n) =>
      kind === "secrets"
        ? `Retirer le secret ${n}`
        : `Retirer la variable ${n}`,
    addName: (kind) =>
      kind === "secrets" ? "Ajouter un secret" : "Ajouter une variable",
  },
});
