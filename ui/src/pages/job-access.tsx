import { useContext, type ReactElement } from "react";
import { ReadOnlyContext } from "../parts/read-only";
import { Button } from "../../../design-system/src/components/Button";
import type { JobAccess } from "./workflow-draft";
import "./job-access.css";
import { Text } from "../parts/field";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

type Operation = "read" | "write";
type ReadGrants = NonNullable<JobAccess["read"]>;
type WriteGrants = NonNullable<JobAccess["write"]>;
type Grants = ReadGrants & WriteGrants;
const operations = ["read", "write"] as const;

// The resources a job reads or writes as a whole.
const shared = [
  { name: "files", grants: operations },
  { name: "memory", grants: operations },
  { name: "scratch", grants: operations },
  { name: "input", grants: ["read"] },
  { name: "output", grants: ["write"] },
  { name: "cache", grants: operations },
  { name: "entries", grants: operations },
  { name: "element", grants: ["write"] },
] as const satisfies { name: keyof Grants; grants: readonly Operation[] }[];
type Shared = (typeof shared)[number]["name"];
// Those a job reads by name, once declared.
const noun = {
  secrets: "secret",
  parameters: "parameter",
  variables: "variable",
} as const;
type Named = keyof typeof noun;
const named: Named[] = ["secrets", "parameters", "variables"];
export type Granted = Shared | "knowledge" | Named;

export function JobAccessEditor({
  access,
  change,
  inherited = {},
}: {
  access: JobAccess;
  inherited?: JobAccess;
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
      {shared.map(({ name, grants }) => (
        <fieldset key={name} className="job-access-resource">
          <legend>{text.resource(name)}</legend>
          <p>{text.resourceHint(name)}</p>
          {grants.map((operation) => (
            <Grant
              key={operation}
              operation={operation}
              title={text.resource(name)}
              canDeny={operation === "read" && name !== "cache" && name !== "entries"}
              configured={(access[operation] as Grants | undefined)?.[name]}
              inherited={
                name === "entries" && operation === "read"
                  ? !!(access.write?.entries || inherited.write?.entries || inherited.read?.entries)
                  : ((inherited[operation] as Grants | undefined)?.[name] ??
                    (operation === "read" && name !== "cache"))
              }
              set={(granted) => set(operation, name, granted)}
            />
          ))}
        </fieldset>
      ))}
      <fieldset className="job-access-resource">
        <legend>{text.resource("knowledge")}</legend>
        <p>{text.knowledgeHint}</p>
        {operations.map((operation) => (
          <NameList
            key={operation}
            operation={operation}
            title={text.resource("knowledge")}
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
      {named.map((kind) => (
        <fieldset key={kind} className="job-access-resource">
          <legend>{text.resource(kind)}</legend>
          <p>{text.retrieval}</p>
          <NameList
            operation="read"
            title={text.resource(kind)}
            custom={text.customNames(kind)}
            item={(n) => `${text[noun[kind]]} ${n}`}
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

// Only reads that default to allowed can override an inherited grant.
function Grant({
  canDeny,
  operation,
  title,
  configured,
  inherited,
  set,
}: {
  operation: Operation;
  title: string;
  canDeny: boolean;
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
        aria-label={text.mode(title, operation)}
        disabled={readOnly}
        value={
          configured === undefined || (!canDeny && !configured)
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
        {canDeny && <option value="false">{text.denied}</option>}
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

export const messages = defineMessages({
  en: {
    intro:
      "By default, jobs can read files, memory, knowledge, inputs and temporary files. Writes require permission. Denied writes appear only in the run's activity. To revoke inherited write access, remove it where it was granted. For knowledge, you can override the prefixes here.",
    resource: (name: Granted): string =>
      ({
        cache: "Build cache",
        entries: "Element entries",
        element: "Element",
        files: "Files",
        memory: "Memory",
        knowledge: "Knowledge",
        secrets: "Secrets",
        parameters: "Parameters",
        variables: "Variables",
        scratch: "Temporary files",
        input: "Inputs",
        output: "Outputs",
      })[name],
    resourceHint: (name: Shared): string =>
      ({
        files:
          "The global files, with the changes made for the job's element. Writes affect only that element.",
        memory:
          "Global memory, with the changes made for the job's element. Writes affect only that element.",
        cache: "Build archives shared across the project.",
        entries: "Entries of this run’s element. Write access includes reading and deleting entries.",
        element: "Change the element’s title or link, close it or reopen it.",
        scratch: "Files shared by jobs in this run.",
        input: "What started the run, and what its finished steps produced.",
        output:
          "Outputs for later steps. The After job also chooses the step's action. If there is no After job, the step's only job chooses the action.",
      })[name],
    operation: (operation: Operation): string =>
      operation === "read" ? "Read" : "Write",
    inheritedGrant: (granted: boolean) =>
      `Inherited / default (${granted ? "allowed" : "denied"})`,
    allowed: "Allowed",
    denied: "Denied",
    knowledgeHint:
      "Each prefix grants access to entries whose keys start with it. Use * for all entries.",
    chosenPrefixes: "Chosen prefixes",
    prefix: (operation: Operation, n: number) =>
      `Knowledge ${operation} prefix ${n}`,
    removePrefix: (operation: Operation, n: number) =>
      `Remove ${operation} prefix ${n}`,
    addPrefix: (operation: Operation) => `Add ${operation} prefix`,
    mode: (title: string, operation: Operation) =>
      `${title} ${operation} mode`,
    inherited: "Inherited / default",
    noAccess: (operation: Operation) => `No ${operation} access`,
    secret: "Secret",
    parameter: "Parameter",
    variable: "Variable",
    retrieval: "Allow retrieval on request. Injected values are also allowed.",
    customNames: (kind: Named) => `Custom ${kind}`,
    removeName: (kind: Named, n: number) => `Remove ${noun[kind]} ${n}`,
    addName: (kind: Named): string => `Add ${noun[kind]}`,
  },
  fr: {
    intro:
      "Par défaut, les jobs lisent les fichiers, la mémoire, les connaissances, les entrées et les fichiers temporaires, et n'écrivent que ce qui est autorisé ici. Une écriture non autorisée n'est conservée que dans l'activité du run. Pour retirer une écriture héritée, supprimez-la là où elle a été autorisée ; pour les connaissances, choisissez ici d'autres préfixes.",
    resource: (name) =>
      ({
        cache: "Cache de compilation",
        entries: "Entrées de l'élément",
        element: "Élément",
        files: "Fichiers",
        memory: "Mémoire",
        knowledge: "Connaissances",
        secrets: "Secrets",
        parameters: "Paramètres",
        variables: "Variables",
        scratch: "Fichiers temporaires",
        input: "Entrées",
        output: "Sorties",
      })[name],
    resourceHint: (name) =>
      ({
        files:
          "Les fichiers globaux, avec les changements faits pour l'élément du job. Les écritures ne concernent que cet élément.",
        memory:
          "La mémoire globale, avec les changements faits pour l'élément du job. Les écritures ne concernent que cet élément.",
        cache: "Archives de compilation partagées dans le projet.",
        entries: "Entrées de l’élément du run. L’écriture autorise aussi la lecture et la suppression.",
        element: "Modifier le titre ou le lien de l’élément, le fermer ou le rouvrir.",
        scratch: "Les fichiers que les jobs du run partagent.",
        input:
          "Ce qui a démarré le run, et ce que ses étapes terminées ont produit.",
        output:
          "Ce que lisent les étapes suivantes. Le job Après de l'étape ou, à défaut, son seul job choisit aussi l'action de l'étape.",
      })[name],
    operation: (operation) => (operation === "read" ? "Lecture" : "Écriture"),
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
    noAccess: (operation) =>
      operation === "read"
        ? "Aucun accès en lecture"
        : "Aucun accès en écriture",
    secret: "Secret",
    parameter: "Paramètre",
    variable: "Variable",
    retrieval:
      "Autoriser la récupération à la demande. Les valeurs injectées sont aussi autorisées.",
    customNames: (kind) =>
      ({
        secrets: "Secrets personnalisés",
        parameters: "Paramètres personnalisés",
        variables: "Variables personnalisées",
      })[kind],
    removeName: (kind, n) =>
      ({
        secrets: `Retirer le secret ${n}`,
        parameters: `Retirer le paramètre ${n}`,
        variables: `Retirer la variable ${n}`,
      })[kind],
    addName: (kind) =>
      ({
        secrets: "Ajouter un secret",
        parameters: "Ajouter un paramètre",
        variables: "Ajouter une variable",
      })[kind],
  },
});
