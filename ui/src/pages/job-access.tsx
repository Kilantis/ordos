import { useContext, type ReactElement } from "react";
import { ReadOnlyContext } from "../parts/read-only";
import { Checkbox } from "../../../design-system/src/components/Checkbox";
import { Button } from "../../../design-system/src/components/Button";
import type { JobAccess } from "./workflow-draft";
import "./job-access.css";
import { Text } from "../parts/field";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

type Operation = "read" | "write";
type ReadGrants = NonNullable<JobAccess["read"]>;
type WriteGrants = NonNullable<JobAccess["write"]>;
type Grants = ReadGrants & WriteGrants;
type Scope = NonNullable<Grants["objects"]>[number];
const nestedScopes: Scope[] = ["project", "element", "run"];
// The storage of the job's workflow: offered, never granted by default.
const workflowScope: Scope = "workflow";
const objectReads: Scope[] = [...nestedScopes, "input", "assets"];
const operations = ["read", "write"] as const;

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
}): ReactElement {
  const text = useMessages(messages);
  function set<Name extends keyof Grants>(
    operation: Operation,
    name: Name,
    grant: Grants[Name] | undefined,
  ): void {
    const grants: Grants = { ...access[operation] };
    if (grant === undefined) delete grants[name];
    else grants[name] = grant;
    const next = { ...access };
    if (Object.keys(grants).length) next[operation] = grants;
    else delete next[operation];
    change(next);
  }
  return (
    <div className="job-access">
      <p>{text.intro}</p>
      <fieldset className="job-access-resource">
        <legend>{text.objects}</legend>
        {operations.map((operation) => (
          <ObjectScopes
            key={operation}
            operation={operation}
            canOutput={canOutput}
            configured={access[operation]?.objects}
            inherited={inherited[operation]?.objects}
            set={(scopes) => set(operation, "objects", scopes)}
          />
        ))}
        <small>{text.outputHint}</small>
      </fieldset>
      <fieldset className="job-access-resource">
        <legend>{text.memory}</legend>
        <p>{text.memoryHint}</p>
        {operations.map((operation) => (
          <MemoryGrant
            key={operation}
            operation={operation}
            configured={access[operation]?.memory}
            inherited={inherited[operation]?.memory ?? operation === "read"}
            set={(granted) => set(operation, "memory", granted)}
          />
        ))}
      </fieldset>
      <fieldset className="job-access-resource">
        <legend>{text.knowledge}</legend>
        <p>{text.knowledgeHint}</p>
        {operations.map((operation) => (
          <NameList
            key={operation}
            operation={operation}
            title={text.knowledge}
            custom={text.chosenPrefixes}
            item={(n) => text.prefix(operation, n)}
            remove={(n) => text.removePrefix(operation, n)}
            add={text.addPrefix(operation)}
            configured={access[operation]?.knowledge}
            inherited={
              inherited[operation]?.knowledge ??
              (operation === "read" ? ["*"] : [])
            }
            set={(prefixes) => set(operation, "knowledge", prefixes)}
          />
        ))}
      </fieldset>
      {(["secrets", "variables"] as const).map((kind) => (
        <fieldset key={kind} className="job-access-resource">
          <legend>{kind === "secrets" ? text.secrets : text.variables}</legend>
          <p>{text.retrieval}</p>
          <NameList
            operation="read"
            title={kind === "secrets" ? text.secrets : text.variables}
            custom={text.customNames(kind)}
            item={(n) =>
              `${kind === "secrets" ? text.secret : text.variable} ${n}`
            }
            remove={(n) => text.removeName(kind, n)}
            add={text.addName(kind)}
            configured={access.read?.[kind]}
            inherited={inherited.read?.[kind] ?? []}
            set={(names) => set("read", kind, names)}
          />
        </fieldset>
      ))}
    </div>
  );
}

function ObjectScopes({
  operation,
  canOutput,
  configured,
  inherited,
  set,
}: {
  operation: Operation;
  canOutput: boolean;
  configured?: Scope[];
  inherited?: Scope[];
  set: (scopes: Scope[] | undefined) => void;
}): ReactElement {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  const allowed =
    operation === "read"
      ? [...objectReads, workflowScope]
      : [
          ...nestedScopes,
          workflowScope,
          ...(canOutput ? ["output" as Scope] : []),
        ];
  const defaults = inherited ?? (operation === "read" ? objectReads : []);
  const effective = configured ?? defaults;
  const choices = [...new Set([...allowed, ...effective])];
  return (
    <div className="job-access-operation">
      <label className="job-access-mode">
        <span>{text.operation(operation)}</span>
        <select
          aria-label={text.mode(text.objects, operation)}
          disabled={readOnly}
          value={configured === undefined ? "default" : "custom"}
          onChange={(event) =>
            set(event.target.value === "default" ? undefined : [...defaults])
          }
        >
          <option value="default">{text.inherited}</option>
          <option value="custom">{text.customScopes}</option>
        </select>
      </label>
      <div
        className="job-access-scopes"
        role="group"
        aria-label={text.scopes(text.objects, operation)}
      >
        {choices.map((scope) => (
          <Checkbox
            key={scope}
            aria-label={text.scope(text.objects, operation, scope)}
            checked={effective.includes(scope)}
            disabled={readOnly || configured === undefined}
            onChange={(event) =>
              set(
                event.target.checked
                  ? [...effective, scope]
                  : effective.filter((one) => one !== scope),
              )
            }
            label={`${scope}${allowed.includes(scope) ? "" : text.notAllowed}`}
          />
        ))}
      </div>
      {!effective.length && (
        <span className="job-access-denied">{text.noAccess(operation)}</span>
      )}
    </div>
  );
}

function MemoryGrant({
  operation,
  configured,
  inherited,
  set,
}: {
  operation: Operation;
  configured?: boolean;
  inherited: boolean;
  set: (granted: boolean | undefined) => void;
}): ReactElement {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  return (
    <label className="job-access-mode">
      <span>{text.operation(operation)}</span>
      <select
        aria-label={text.mode(text.memory, operation)}
        disabled={readOnly}
        value={
          configured === undefined || (operation === "write" && !configured)
            ? "default"
            : String(configured)
        }
        onChange={(event) =>
          set(
            event.target.value === "default"
              ? undefined
              : event.target.value === "true",
          )
        }
      >
        <option value="default">{text.inheritedGrant(inherited)}</option>
        <option value="true">{text.allowed}</option>
        {operation === "read" && <option value="false">{text.denied}</option>}
      </select>
    </label>
  );
}

// A list of names or prefixes, inherited until the job sets its own.
function NameList({
  operation,
  title,
  custom,
  item,
  remove,
  add,
  configured,
  inherited,
  set,
}: {
  operation: Operation;
  title: string;
  custom: string;
  item: (n: number) => string;
  remove: (n: number) => string;
  add: string;
  configured?: string[];
  inherited: string[];
  set: (values: string[] | undefined) => void;
}): ReactElement {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  const values = configured ?? inherited;
  return (
    <>
      <label className="job-access-mode">
        <span>{text.operation(operation)}</span>
        <select
          aria-label={text.mode(title, operation)}
          disabled={readOnly}
          value={configured === undefined ? "default" : "custom"}
          onChange={(event) =>
            set(event.target.value === "default" ? undefined : [...inherited])
          }
        >
          <option value="default">{text.inherited}</option>
          <option value="custom">{custom}</option>
        </select>
      </label>
      <fieldset
        className="job-access-names"
        disabled={readOnly || configured === undefined}
      >
        {values.map((value, at) => (
          <div className="job-access-operation" key={at}>
            <Text
              label={item(at + 1)}
              width="medium"
              value={value}
              set={(next) =>
                set(values.map((one, index) => (index === at ? next : one)))
              }
            />
            {!readOnly && (
              <Button
                type="button"
                variant="outline"
                onClick={() => set(values.filter((_, index) => index !== at))}
              >
                {remove(at + 1)}
              </Button>
            )}
          </div>
        ))}
        {!values.length && (
          <span className="job-access-denied">{text.noAccess(operation)}</span>
        )}
      </fieldset>
      {!readOnly && (
        <Button
          type="button"
          variant="outline"
          onClick={() => set([...values, ""])}
        >
          {add}
        </Button>
      )}
    </>
  );
}

const messages = defineMessages({
  en: {
    intro:
      "Element and run mean this job's element and run. Workflow storage is shared across its runs and needs an explicit grant. workflow/assets/ contains read-only assets from the run's version. Custom scopes replace inherited scopes; an empty selection denies access.",
    objects: "Objects",
    memory: "Memory",
    knowledge: "Knowledge",
    operation: (operation: Operation): string =>
      operation === "read" ? "Read" : "Write",
    memoryHint:
      "Jobs read global memory with the changes made for their element. Writes affect only that element. To revoke inherited write access, remove it where it was granted.",
    inheritedGrant: (granted: boolean) =>
      `Inherited / default (${granted ? "allowed" : "denied"})`,
    allowed: "Allowed",
    denied: "Denied",
    knowledgeHint:
      "Each prefix grants the entries whose key starts with it. * grants every entry.",
    chosenPrefixes: "Chosen prefixes",
    prefix: (operation: Operation, n: number) =>
      `Knowledge ${operation} prefix ${n}`,
    removePrefix: (operation: Operation, n: number) =>
      `Remove ${operation} prefix ${n}`,
    addPrefix: (operation: Operation) => `Add ${operation} prefix`,
    mode: (title: string, operation: Operation) =>
      `${title} ${operation} mode`,
    inherited: "Inherited / default",
    customScopes: "Custom scopes",
    scopes: (title: string, operation: Operation) =>
      `${title} ${operation} scopes`,
    scope: (title: string, operation: Operation, scope: string) =>
      `${title} ${operation} ${scope}`,
    notAllowed: " (not allowed)",
    noAccess: (operation: Operation) => `No ${operation} access`,
    outputHint: "Only after, or the sole job without after, can write output.",
    secrets: "Secrets",
    variables: "Variables",
    secret: "Secret",
    variable: "Variable",
    retrieval: "Allow retrieval on request. Injected values are also allowed.",
    customNames: (kind: "secrets" | "variables") => `Custom ${kind}`,
    removeName: (kind: "secrets" | "variables", n: number) =>
      kind === "secrets" ? `Remove secret ${n}` : `Remove variable ${n}`,
    addName: (kind: "secrets" | "variables"): string =>
      kind === "secrets" ? "Add secret" : "Add variable",
  },
  fr: {
    intro:
      "Element et run désignent ceux de ce job. Le stockage workflow est partagé entre ses runs et exige une permission explicite. workflow/assets/ contient les assets de la version du run, en lecture seule. Les portées personnalisées remplacent les portées héritées ; une sélection vide refuse l'accès.",
    objects: "Objets",
    memory: "Mémoire",
    knowledge: "Connaissances",
    operation: (operation) => (operation === "read" ? "Lecture" : "Écriture"),
    memoryHint:
      "Les jobs lisent la mémoire globale avec les changements faits pour leur élément. Les écritures concernent uniquement cet élément. Pour retirer un droit d'écriture hérité, supprimez-le là où il a été accordé.",
    inheritedGrant: (granted) =>
      `Hérité / par défaut (${granted ? "autorisé" : "refusé"})`,
    allowed: "Autorisé",
    denied: "Refusé",
    knowledgeHint:
      "Chaque préfixe autorise les entrées dont la clé commence par lui. * autorise toutes les entrées.",
    chosenPrefixes: "Préfixes choisis",
    prefix: (operation, n) =>
      `Connaissances : préfixe ${n} en ${operation === "read" ? "lecture" : "écriture"}`,
    removePrefix: (operation, n) =>
      `Retirer le préfixe ${n} en ${operation === "read" ? "lecture" : "écriture"}`,
    addPrefix: (operation) =>
      `Ajouter un préfixe en ${operation === "read" ? "lecture" : "écriture"}`,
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
