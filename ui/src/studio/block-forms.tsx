// The form of each block kind, and the sentence that sums it up.
import { useId } from "react";
import type { ReactElement } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { Field } from "../../../design-system/src/components/Field";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Close, Plus } from "../../../design-system/src/components/icons";
import { Disclosure } from "../../../design-system/src/components/Disclosure";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { Checkbox, Choice, Text, TextArea } from "../parts/field";
import { AgentContext } from "../prompts/agent-context";
import type { ContextLayers } from "../prompts/agent-context";
import type { Origin } from "../prompts/origin";
import type { PromptPiece } from "../prompts/pieces";
import type { JobDraft, JobInstruction } from "../pages/workflow-draft";
import type { Block, BlockKind } from "./model/blocks";

export type BlockOf<Kind extends BlockKind> = Extract<Block, { kind: Kind }>;

// The context an agent block needs to show what the agent receives.
export interface AgentSetting {
  job: JobDraft;
  layers: ContextLayers;
  prompts: Record<string, string>;
  origins: Record<string, Origin>;
  setContext: (patch: {
    context?: PromptPiece[];
    inheritContext?: boolean;
  }) => void;
}

// What the step does with each result, for the result block.
export interface ResultSetting {
  // The results the step's transitions wait for, with where each leads.
  known: { action: string; leads: string }[];
  // What happens after a result without a transition, as a clause.
  otherwise: string;
}

// The blocks offered when adding one, in the order shown.
export const blockKinds: BlockKind[] = [
  "agent",
  "shell",
  "fetch",
  "input",
  "store",
  "publish",
  "result",
  "secret",
  "variable",
  "advanced",
];

export function useBlockText() {
  return useMessages(messages);
}

export type BlockText = ReturnType<typeof useBlockText>;

export function blockTitle(text: BlockText, kind: BlockKind): string {
  return text.kind(kind);
}

// One line saying what the block does.
export function blockSummary(text: BlockText, block: Block): string {
  const or = (value: string) => value || "…";
  switch (block.kind) {
    case "agent":
      return block.command ? text.runsAgent(block.command) : text.agentToSet;
    case "shell":
      return block.script.split("\n")[0] || text.empty;
    case "fetch":
      return text.fetches(
        block.sources.filter(Boolean).join(", ") || "…",
        or(block.destination),
      );
    case "store":
      return text.stores(or(block.source), or(block.key));
    case "publish":
      return text.publishes(or(block.source), or(block.name));
    case "result":
      return block.action ? text.ends(block.action) : text.resultToSet;
    case "input":
      return block.file ? text.readsInput(block.file) : text.printsInput;
    case "secret":
      return text.writesSecret(or(block.name), or(block.path));
    case "variable":
      return text.writesVariable(or(block.name), or(block.path));
    case "advanced":
      return `${block.type === "cmd" ? "" : `ordosw ${block.type} `}${block.command}`;
  }
}

// The object scopes a key can start with, and what they mean.
const readScopes = ["project", "element", "run", "input", "assets", "workflow"];
const writeScopes = ["run", "element", "project", "workflow"];

// A key as a scope and a path, or the whole key when it names no scope.
function splitKey(key: string, scopes: string[]): { scope: string; path: string } {
  const at = key.indexOf("/");
  const first = at < 0 ? key : key.slice(0, at);
  if (scopes.includes(first))
    return { scope: first, path: at < 0 ? "" : key.slice(at + 1) };
  return { scope: "", path: key };
}

function KeyField({
  label,
  value,
  set,
  scopes,
}: {
  label: string;
  value: string;
  set: (value: string) => void;
  scopes: string[];
}): ReactElement {
  const text = useMessages(messages);
  const { scope, path } = splitKey(value, scopes);
  const join = (nextScope: string, nextPath: string) =>
    set(nextScope ? `${nextScope}/${nextPath}` : nextPath);
  return (
    <div className="studio-key">
      <Choice
        label={label}
        width="medium"
        value={scope}
        options={["", ...scopes]}
        optionLabel={(option) =>
          option === "" ? text.otherKey : text.scope(option)
        }
        set={(next) => join(next, path)}
      />
      <Text
        label={scope ? text.pathIn(text.scope(scope)) : text.fullKey}
        width="long"
        value={path}
        placeholder={scope ? "reports/review.json" : "run/reports/review.json"}
        set={(next) => join(scope, next)}
      />
    </div>
  );
}

// The action name of a result, with the step's known results to choose from.
function ResultName({
  value,
  set,
  result,
}: {
  value: string;
  set: (value: string) => void;
  result: ResultSetting;
}): ReactElement {
  const text = useMessages(messages);
  const id = useId();
  const known = result.known.find((one) => one.action === value);
  return (
    <>
      <Field
        id={id}
        label={text.resultName}
        hint={text.resultHint}
        width="medium"
        error={
          value && !/^[A-Za-z][A-Za-z0-9-]*$/.test(value)
            ? text.resultNameRule
            : undefined
        }
      >
        {(control) => (
          <>
            <input
              {...control}
              value={value}
              list={`${id}-known`}
              spellCheck={false}
              placeholder="approved"
              onChange={(event) => set(event.target.value)}
            />
            <datalist id={`${id}-known`}>
              {result.known.map((one) => (
                <option key={one.action} value={one.action} />
              ))}
            </datalist>
          </>
        )}
      </Field>
      {result.known.length > 0 && (
        <div className="studio-results" aria-label={text.knownResults}>
          {result.known.map((one) => (
            <button
              key={one.action}
              type="button"
              className="studio-results__choice"
              aria-pressed={one.action === value}
              onClick={() => set(one.action)}
            >
              <strong>{one.action}</strong> → {one.leads}
            </button>
          ))}
        </div>
      )}
      <p className="studio-note" role="status">
        {value
          ? known
            ? text.leadsTo(value, known.leads)
            : text.noTransition(value, result.otherwise)
          : text.chooseResult}
      </p>
    </>
  );
}

export function BlockForm({
  block,
  set,
  agent,
  result,
}: {
  block: Block;
  set: (block: Block) => void;
  agent: AgentSetting;
  result: ResultSetting;
}): ReactElement {
  const text = useMessages(messages);
  switch (block.kind) {
    case "agent":
      return (
        <>
          <div className="studio-fields">
            <Text
              label={text.agentCommand}
              width="long"
              value={block.command}
              placeholder="claude -p"
              hint={text.agentCommandHint}
              set={(command) => set({ ...block, command })}
            />
            <Choice
              label={text.agentInput}
              width="medium"
              value={block.input}
              options={["stdin", "env"]}
              optionLabel={(value) =>
                value === "stdin" ? text.stdin : text.env
              }
              set={(input) =>
                set({ ...block, input: input as "stdin" | "env" })
              }
            />
          </div>
          <AgentContext
            layers={agent.layers}
            job={agent.job.name}
            context={agent.job.context ?? []}
            keep={agent.job.inheritContext !== false}
            setContext={agent.setContext}
            instructions={block.prompt}
            setInstructions={(prompt) => set({ ...block, prompt })}
            prompts={agent.prompts}
            origins={agent.origins}
          />
        </>
      );
    case "shell":
      return (
        <TextArea
          label={text.script}
          hint={text.scriptHint}
          rows={6}
          value={block.script}
          set={(script) => set({ ...block, script })}
        />
      );
    case "fetch":
      return (
        <>
          {block.sources.map((source, at) => (
            <div className="studio-row" key={at}>
              <KeyField
                label={block.sources.length > 1 ? text.sourceNumber(at + 1) : text.source}
                value={source}
                scopes={readScopes}
                set={(next) =>
                  set({
                    ...block,
                    sources: block.sources.map((one, index) =>
                      index === at ? next : one,
                    ),
                  })
                }
              />
              {block.sources.length > 1 && (
                <IconButton
                  label={text.removeSource(at + 1)}
                  onClick={() =>
                    set({
                      ...block,
                      sources: block.sources.filter((_, index) => index !== at),
                    })
                  }
                >
                  <Close size={16} />
                </IconButton>
              )}
            </div>
          ))}
          <Button
            variant="quiet"
            icon={<Plus size={16} />}
            onClick={() => set({ ...block, sources: [...block.sources, ""] })}
          >
            {text.addSource}
          </Button>
          <Text
            label={text.destination}
            hint={text.destinationHint}
            width="long"
            value={block.destination}
            placeholder="./inputs/"
            set={(destination) => set({ ...block, destination })}
          />
          <Checkbox
            label={text.recursive}
            value={block.recursive}
            set={(recursive) => set({ ...block, recursive })}
          />
          <Checkbox
            label={text.ignoreMissing}
            value={block.ignoreMissing}
            set={(ignoreMissing) => set({ ...block, ignoreMissing })}
          />
          <Checkbox
            label={text.extract}
            value={block.extract}
            set={(extract) => set({ ...block, extract })}
          />
        </>
      );
    case "store":
      return (
        <>
          <Text
            label={text.localFile}
            width="long"
            value={block.source}
            placeholder="./report.json"
            set={(source) => set({ ...block, source })}
          />
          <KeyField
            label={text.storeIn}
            value={block.key}
            scopes={writeScopes}
            set={(key) => set({ ...block, key })}
          />
          <Checkbox
            label={text.recursive}
            value={block.recursive}
            set={(recursive) => set({ ...block, recursive })}
          />
        </>
      );
    case "publish":
      return (
        <>
          <p className="studio-note">{text.publishNote}</p>
          <Text
            label={text.localFile}
            width="long"
            value={block.source}
            placeholder="./review.json"
            set={(source) => set({ ...block, source })}
          />
          <Text
            label={text.outputName}
            width="long"
            value={block.name}
            placeholder="review.json"
            set={(name) => set({ ...block, name })}
          />
          <Checkbox
            label={text.recursive}
            value={block.recursive}
            set={(recursive) => set({ ...block, recursive })}
          />
        </>
      );
    case "result":
      return (
        <>
          <ResultName
            value={block.action}
            set={(action) => set({ ...block, action })}
            result={result}
          />
          <Choice
            label={text.body}
            width="medium"
            value={block.body.from}
            options={["none", "text", "file"]}
            optionLabel={(value) =>
              ({ none: text.noBody, text: text.textBody, file: text.fileBody })[
                value as "none" | "text" | "file"
              ]
            }
            set={(from) =>
              set({
                ...block,
                body:
                  from === "file"
                    ? { from, file: "" }
                    : from === "text"
                      ? { from, text: "" }
                      : { from: "none" },
              })
            }
          />
          {block.body.from === "file" && (
            <Text
              label={text.bodyFile}
              width="long"
              value={block.body.file}
              placeholder="result.json"
              set={(file) => set({ ...block, body: { from: "file", file } })}
            />
          )}
          {block.body.from === "text" && (
            <TextArea
              label={text.bodyText}
              rows={3}
              value={block.body.text}
              set={(value) =>
                set({ ...block, body: { from: "text", text: value } })
              }
            />
          )}
          <Disclosure
            title={text.otherElement}
            defaultOpen={!!(block.elementType || block.elementId)}
          >
            <p className="studio-note">{text.otherElementNote}</p>
            <div className="studio-fields">
              <Text
                label={text.elementType}
                width="medium"
                value={block.elementType}
                set={(elementType) => set({ ...block, elementType })}
              />
              <Text
                label={text.elementId}
                width="medium"
                value={block.elementId}
                set={(elementId) => set({ ...block, elementId })}
              />
            </div>
          </Disclosure>
        </>
      );
    case "input":
      return (
        <Text
          label={text.inputFile}
          hint={text.inputFileHint}
          width="long"
          value={block.file}
          placeholder="events.json"
          set={(file) => set({ ...block, file })}
        />
      );
    case "secret":
      return (
        <div className="studio-fields">
          <Text
            label={text.secretName}
            width="medium"
            value={block.name}
            set={(name) => set({ ...block, name })}
          />
          <Text
            label={text.filePath}
            width="long"
            value={block.path}
            placeholder="./token"
            set={(path) => set({ ...block, path })}
          />
          <Text
            label={text.fileMode}
            hint={text.fileModeHint}
            width="short"
            value={block.mode}
            placeholder="0600"
            set={(mode) => set({ ...block, mode })}
          />
        </div>
      );
    case "variable":
      return (
        <div className="studio-fields">
          <Text
            label={text.variableName}
            width="medium"
            value={block.name}
            set={(name) => set({ ...block, name })}
          />
          <Text
            label={text.filePath}
            width="long"
            value={block.path}
            placeholder="./ca.pem"
            set={(path) => set({ ...block, path })}
          />
        </div>
      );
    case "advanced":
      return (
        <>
          <p className="studio-note">{text.advancedNote}</p>
          <Choice
            label={text.commandKind}
            width="medium"
            value={block.type}
            options={[
              "cmd",
              "objects",
              "input",
              "output",
              "knowledge",
              "memory",
              "secret",
              "variable",
            ]}
            optionLabel={(value) =>
              value === "cmd" ? text.shellKind : `ordosw ${value}`
            }
            set={(type) =>
              set({ ...block, type: type as JobInstruction["type"] })
            }
          />
          <TextArea
            label={text.arguments}
            rows={3}
            value={block.command}
            set={(command) => set({ ...block, command })}
          />
        </>
      );
  }
}

const messages = defineMessages({
  en: {
    kind: (kind: BlockKind): string =>
      ({
      agent: "AI agent",
      shell: "Shell script",
      fetch: "Fetch files",
      input: "Read the run's input",
      store: "Save files",
      publish: "Publish a file as output",
      result: "Finish with a result",
      secret: "Write a secret to a file",
      variable: "Write a variable to a file",
      advanced: "Other ordosw command",
    })[kind],
    description: (kind: BlockKind): string =>
      ({
      agent: "An agent works from your instructions.",
      shell: "Commands run as written.",
      fetch: "Copy files of the project, the element or the run into the job.",
      input: "Save what started the run, such as the received events.",
      store: "Keep files for later steps or runs.",
      publish: "Hand a file to the step that follows.",
      result: "Tell ordos how the step ended; it chooses what comes next.",
      secret: "Make a secret available to the commands.",
      variable: "Make a project variable available to the commands.",
      advanced: "Any ordosw command, written by hand.",
    })[kind],
    scope: (scope: string): string =>
      ({
      project: "The project",
      element: "The element",
      run: "This run",
      input: "The run's input",
      assets: "Shared assets",
      workflow: "The workflow",
    } as Record<string, string>)[scope] ?? scope,
    runsAgent: (command: string) => `Runs ${command}`,
    agentToSet: "Launch command to set",
    empty: "Empty",
    fetches: (sources: string, destination: string) =>
      `${sources} → ${destination}`,
    stores: (source: string, key: string) => `${source} → ${key}`,
    publishes: (source: string, name: string) => `${source} → output ${name}`,
    ends: (action: string) => `Result: ${action}`,
    resultToSet: "Result to choose",
    readsInput: (file: string) => `Into ${file}`,
    printsInput: "Printed in the log",
    writesSecret: (name: string, path: string) => `${name} → ${path}`,
    writesVariable: (name: string, path: string) => `${name} → ${path}`,
    otherKey: "Another key",
    pathIn: (scope: string) => `Path in ${scope.toLowerCase()}`,
    fullKey: "Key",
    resultName: "Result",
    resultHint: "Letters, digits and hyphens, beginning with a letter.",
    resultNameRule: "Use letters, digits and hyphens, beginning with a letter.",
    knownResults: "Results the step expects",
    leadsTo: (action: string, leads: string) =>
      `When the job ends with ${action}, the run goes to ${leads}.`,
    noTransition: (action: string, otherwise: string) =>
      `No transition of the step waits for ${action}: ${otherwise}. Add a transition to the step to choose another destination.`,
    chooseResult:
      "Choose the result this job gives. The step's transitions decide what follows.",
    agentCommand: "Launch command",
    agentCommandHint: "The program of the agent, as installed in the image.",
    agentInput: "How the agent receives its instructions",
    stdin: "On its standard input",
    env: "In the ORDOS_PROMPT variable",
    script: "Commands",
    scriptHint:
      "Run in one shell, in order; a failing command stops the job.",
    source: "Fetch from",
    sourceNumber: (n: number) => `Source ${n}`,
    removeSource: (n: number) => `Remove source ${n}`,
    addSource: "Add a source",
    destination: "Into",
    destinationHint: "A path in the job; a folder ends with /.",
    recursive: "A whole folder",
    ignoreMissing: "Go on when it does not exist",
    extract: "Extract the archive",
    localFile: "File in the job",
    storeIn: "Save in",
    publishNote:
      "Only the job that gives the step's result can publish output.",
    outputName: "Name in the output",
    body: "Data sent with the result",
    noBody: "None",
    textBody: "Text",
    fileBody: "A file of the job",
    bodyFile: "File",
    bodyText: "Text",
    otherElement: "Continue on another element",
    otherElementNote:
      "By default the next run keeps the current element. Give a type and an ID to continue on another one.",
    elementType: "Element type",
    elementId: "Element ID",
    inputFile: "Save into",
    inputFileHint:
      "The list of events and attachments that started the run. Empty prints it in the log.",
    secretName: "Secret",
    variableName: "Variable",
    filePath: "File",
    fileMode: "File mode",
    fileModeHint: "Empty uses 0600.",
    advancedNote:
      "This command has no form: it is kept as written.",
    commandKind: "Command",
    shellKind: "Shell",
    arguments: "Arguments",
  },
  fr: {
    kind: (kind) =>
      ({
      agent: "Agent IA",
      shell: "Script shell",
      fetch: "Récupérer des fichiers",
      input: "Lire l'entrée du run",
      store: "Enregistrer des fichiers",
      publish: "Publier un fichier en sortie",
      result: "Terminer avec un résultat",
      secret: "Écrire un secret dans un fichier",
      variable: "Écrire une variable dans un fichier",
      advanced: "Autre commande ordosw",
    })[kind],
    description: (kind) =>
      ({
      agent: "Un agent travaille à partir de vos consignes.",
      shell: "Des commandes exécutées telles quelles.",
      fetch: "Copier dans le job des fichiers du projet, de l'élément ou du run.",
      input: "Enregistrer ce qui a démarré le run, comme les événements reçus.",
      store: "Conserver des fichiers pour les étapes ou les runs suivants.",
      publish: "Transmettre un fichier à l'étape qui suit.",
      result: "Dire à ordos comment l'étape s'est terminée ; il choisit la suite.",
      secret: "Mettre un secret à la disposition des commandes.",
      variable: "Mettre une variable du projet à la disposition des commandes.",
      advanced: "Toute commande ordosw, écrite à la main.",
    })[kind],
    scope: (scope) =>
      ({
      project: "Le projet",
      element: "L'élément",
      run: "Ce run",
      input: "L'entrée du run",
      assets: "Les assets partagés",
      workflow: "Le workflow",
    } as Record<string, string>)[scope] ?? scope,
    runsAgent: (command) => `Lance ${command}`,
    agentToSet: "Commande de lancement à renseigner",
    empty: "Vide",
    fetches: (sources, destination) => `${sources} → ${destination}`,
    stores: (source, key) => `${source} → ${key}`,
    publishes: (source, name) => `${source} → sortie ${name}`,
    ends: (action) => `Résultat : ${action}`,
    resultToSet: "Résultat à choisir",
    readsInput: (file) => `Dans ${file}`,
    printsInput: "Affichée dans le journal",
    writesSecret: (name, path) => `${name} → ${path}`,
    writesVariable: (name, path) => `${name} → ${path}`,
    otherKey: "Autre clé",
    pathIn: (scope) => `Chemin dans ${scope.toLowerCase()}`,
    fullKey: "Clé",
    resultName: "Résultat",
    resultHint: "Lettres, chiffres et tirets, en commençant par une lettre.",
    resultNameRule:
      "Utilisez des lettres, des chiffres et des tirets, en commençant par une lettre.",
    knownResults: "Résultats attendus par l'étape",
    leadsTo: (action, leads) =>
      `Quand le job se termine avec ${action}, le run va vers ${leads}.`,
    noTransition: (action, otherwise) =>
      `Aucune transition de l'étape n'attend ${action} : ${otherwise}. Ajoutez une transition à l'étape pour choisir une autre destination.`,
    chooseResult:
      "Choisissez le résultat que donne ce job. Les transitions de l'étape décident de la suite.",
    agentCommand: "Commande de lancement",
    agentCommandHint: "Le programme de l'agent, tel qu'installé dans l'image.",
    agentInput: "Comment l'agent reçoit ses consignes",
    stdin: "Sur son entrée standard",
    env: "Dans la variable ORDOS_PROMPT",
    script: "Commandes",
    scriptHint:
      "Exécutées dans un même shell, dans l'ordre ; une commande en échec arrête le job.",
    source: "Récupérer depuis",
    sourceNumber: (n) => `Source ${n}`,
    removeSource: (n) => `Retirer la source ${n}`,
    addSource: "Ajouter une source",
    destination: "Vers",
    destinationHint: "Un chemin dans le job ; un dossier se termine par /.",
    recursive: "Tout un dossier",
    ignoreMissing: "Continuer s'il n'existe pas",
    extract: "Décompresser l'archive",
    localFile: "Fichier du job",
    storeIn: "Enregistrer dans",
    publishNote:
      "Seul le job qui donne le résultat de l'étape peut publier une sortie.",
    outputName: "Nom dans la sortie",
    body: "Données jointes au résultat",
    noBody: "Aucune",
    textBody: "Un texte",
    fileBody: "Un fichier du job",
    bodyFile: "Fichier",
    bodyText: "Texte",
    otherElement: "Continuer sur un autre élément",
    otherElementNote:
      "Par défaut, le run suivant garde l'élément courant. Indiquez un type et un identifiant pour continuer sur un autre.",
    elementType: "Type d'élément",
    elementId: "Identifiant de l'élément",
    inputFile: "Enregistrer dans",
    inputFileHint:
      "La liste des événements et pièces jointes qui ont démarré le run. Vide, elle est affichée dans le journal.",
    secretName: "Secret",
    variableName: "Variable",
    filePath: "Fichier",
    fileMode: "Droits du fichier",
    fileModeHint: "Vide : 0600.",
    advancedNote:
      "Cette commande n'a pas de formulaire : elle est conservée telle quelle.",
    commandKind: "Commande",
    shellKind: "Shell",
    arguments: "Arguments",
  },
});
