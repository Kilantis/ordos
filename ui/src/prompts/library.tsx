import { useContext, useState } from "react";
import type { ReactElement, ReactNode } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { Dialog } from "../../../design-system/src/components/Dialog";
import { ChevronLeft, Plus } from "../../../design-system/src/components/icons";
import { Checkbox, Text } from "../parts/field";
import { ReadOnlyContext } from "../parts/read-only";
import { PromptEditor } from "./editor";
import { OriginTag, type Origin } from "./origin";
import { characters, PromptPieces } from "./prompt-pieces";
import {
  pieceName,
  promptFile,
  promptName,
  type PromptPiece,
} from "./pieces";
import type { PromptUse } from "./usages";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./prompts.css";

// The selection of the context, pinned at the top of a library.
export const CONTEXT = "";

export interface LibraryContext {
  title: string;
  hint: string;
  pieces: PromptPiece[];
  set: (pieces: PromptPiece[]) => void;
  // The context received before, at a workflow: the project's.
  inherited?: PromptPiece[];
  keep?: boolean;
  setKeep?: (keep: boolean) => void;
  notes?: ReactNode;
}

// Prompts by name, beside the context of their level: a list to choose
// from, and the prompt or context chosen. A workflow's library also lists
// the project prompts it reads as they are, which it can replace.
export function PromptLibrary({
  label,
  origin,
  own,
  inherited = {},
  available,
  origins,
  directory,
  context,
  uses,
  openUse,
  change,
  rename,
  nameProblem,
  override,
  selected,
  select,
}: {
  label: string;
  // The level of the prompts declared here.
  origin: "project" | "workflow";
  own: Record<string, string>;
  inherited?: Record<string, string>;
  // Every prompt a piece can name, and where it comes from.
  available: Record<string, string>;
  origins: Record<string, Origin>;
  // The directory an export writes the prompt files to.
  directory: string;
  context: LibraryContext;
  uses: (name: string) => PromptUse[];
  openUse?: (use: PromptUse) => void;
  change: (prompts: Record<string, string>) => void;
  rename: (name: string, next: string) => void;
  nameProblem?: (name: string | undefined, next: string) => string | undefined;
  override?: (name: string) => void;
  selected: string;
  select: (name: string) => void;
}): ReactElement {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  const [search, setSearch] = useState("");
  // On a narrow screen, the list or the selection is shown.
  const [focused, setFocused] = useState(false);
  const [naming, setNaming] = useState<{ name?: string }>();
  const matches = (name: string) =>
    name.toLowerCase().includes(search.trim().toLowerCase());
  const ownNames = Object.keys(own)
    .sort((a, b) => a.localeCompare(b))
    .filter(matches);
  const inheritedNames = Object.keys(inherited)
    .filter((name) => !Object.hasOwn(own, name))
    .sort((a, b) => a.localeCompare(b))
    .filter(matches);
  const current =
    selected === CONTEXT ||
    Object.hasOwn(own, selected) ||
    Object.hasOwn(inherited, selected)
      ? selected
      : CONTEXT;
  const choose = (name: string) => {
    select(name);
    setFocused(true);
  };
  const item = (name: string, body: string, from: Origin) => {
    const count = uses(name).length;
    return (
      <button
        key={name}
        type="button"
        className={`prompt-library__item${current === name ? " prompt-library__item--on" : ""}${from !== origin ? " prompt-library__item--inherited" : ""}`}
        aria-current={current === name ? "true" : undefined}
        onClick={() => choose(name)}
      >
        <span className="prompt-library__name">
          {from !== origin && <OriginTag origin={from} />}
          <span>{name}</span>
        </span>
        <span className="prompt-library__meta">
          {from === origin
            ? text.meta(
                promptFile(name),
                characters(body),
                count ? text.used(count) : text.unused,
              )
            : text.inheritedMeta(characters(body))}
        </span>
      </button>
    );
  };

  return (
    <section className="prompt-library" aria-label={label}>
      <div
        className={`prompt-library__grid${focused ? " prompt-library__grid--focused" : ""}`}
      >
        <nav className="prompt-library__list" aria-label={text.list(label)}>
          <span className="prompt-library__group">{text.receivedFirst}</span>
          <button
            type="button"
            className={`prompt-library__item prompt-library__item--context${current === CONTEXT ? " prompt-library__item--on" : ""}`}
            aria-current={current === CONTEXT ? "true" : undefined}
            onClick={() => choose(CONTEXT)}
          >
            <span className="prompt-library__name">
              <span>{context.title}</span>
            </span>
            <span className="prompt-library__chips">
              {[
                ...(context.keep !== false ? (context.inherited ?? []) : []),
                ...context.pieces,
              ].map((piece, at) => (
                <span key={at}>
                  {"text" in piece ? text.textChip : pieceName(piece)}
                </span>
              ))}
              {context.pieces.length +
                (context.keep !== false
                  ? (context.inherited?.length ?? 0)
                  : 0) ===
                0 && <em>{text.emptyContext}</em>}
            </span>
          </button>
          <span className="prompt-library__group">
            {origin === "project"
              ? text.prompts(Object.keys(own).length)
              : text.ownPrompts(Object.keys(own).length)}
            {!readOnly && (
              <Button
                variant="quiet"
                icon={<Plus size={14} />}
                onClick={() => setNaming({})}
              >
                {text.newPrompt}
              </Button>
            )}
          </span>
          <input
            className="prompt-library__search"
            type="search"
            aria-label={text.search}
            placeholder={text.search}
            value={search}
            onChange={(event) => setSearch(event.target.value)}
          />
          {ownNames.map((name) => item(name, own[name], origin))}
          {ownNames.length === 0 && (
            <p className="prompt-library__none">
              {search ? text.noMatch : text.noPrompt}
            </p>
          )}
          {Object.keys(inherited).length > 0 && (
            <>
              <span className="prompt-library__group">
                {text.fromProject(inheritedNames.length)}
              </span>
              {inheritedNames.map((name) =>
                item(name, inherited[name], "project"),
              )}
            </>
          )}
        </nav>
        <div className="prompt-library__detail">
          <Button
            variant="quiet"
            className="prompt-library__back"
            icon={<ChevronLeft size={14} />}
            onClick={() => setFocused(false)}
          >
            {text.back}
          </Button>
          {current === CONTEXT ? (
            <ContextDetail
              context={context}
              origin={origin}
              available={available}
              origins={origins}
            />
          ) : (
            <PromptDetail
              key={current}
              name={current}
              body={
                Object.hasOwn(own, current) ? own[current] : inherited[current]
              }
              from={Object.hasOwn(own, current) ? origin : "project"}
              directory={Object.hasOwn(own, current) ? directory : "prompts/"}
              uses={uses(current)}
              openUse={openUse}
              change={
                Object.hasOwn(own, current)
                  ? (body) => change({ ...own, [current]: body })
                  : undefined
              }
              rename={() => setNaming({ name: current })}
              remove={() => {
                const next = { ...own };
                delete next[current];
                change(next);
                select(CONTEXT);
              }}
              override={
                override && !Object.hasOwn(own, current)
                  ? () => override(current)
                  : undefined
              }
            />
          )}
        </div>
      </div>
      {naming && (
        <NameDialog
          name={naming.name}
          nameProblem={nameProblem}
          own={own}
          inherited={inherited}
          directory={directory}
          close={() => setNaming(undefined)}
          apply={(next) => {
            if (naming.name === undefined) change({ ...own, [next]: "" });
            else rename(naming.name, next);
            setNaming(undefined);
            select(next);
            setFocused(true);
          }}
        />
      )}
    </section>
  );
}

function PromptDetail({
  name,
  body,
  from,
  directory,
  uses,
  openUse,
  change,
  rename,
  remove,
  override,
}: {
  name: string;
  body: string;
  from: Origin;
  directory: string;
  uses: PromptUse[];
  openUse?: (use: PromptUse) => void;
  // Absent for a prompt read as it is.
  change?: (body: string) => void;
  rename: () => void;
  remove: () => void;
  override?: () => void;
}): ReactElement {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  const editable = !readOnly && change !== undefined;
  // A variable names this prompt by its value, which a rename does not change.
  const chosen = uses.some((use) => use.variable !== undefined);
  return (
    <article className="prompt-library__card" aria-label={name}>
      <header className="prompt-library__head">
        <h3>{name}</h3>
        <code>
          {directory}
          {promptFile(name)}
        </code>
        <OriginTag origin={from} />
        {editable && (
          <span className="prompt-library__actions">
            <Button
              disabled={chosen}
              title={chosen ? text.chosen : undefined}
              onClick={rename}
            >
              {text.rename}
            </Button>
            <Button
              variant="quiet"
              disabled={uses.length > 0}
              title={uses.length > 0 ? text.inUse : undefined}
              onClick={remove}
            >
              {text.remove}
            </Button>
          </span>
        )}
      </header>
      {change === undefined && (
        <p className="prompt-library__callout">
          {text.readAsItIs}
          {override && !readOnly && (
            <Button onClick={override}>{text.override}</Button>
          )}
        </p>
      )}
      <PromptEditor
        label={text.textOf(name)}
        readOnly={!editable}
        body={body}
        set={(next) => change?.(next)}
      />
      <div className="prompt-library__uses">
        <h4>{text.usedBy}</h4>
        {uses.length === 0 ? (
          <p className="prompt-library__none">{text.noUse}</p>
        ) : (
          <ul>
            {uses.map((use, at) => (
              <li key={at}>
                <OriginTag origin={use.origin} name={use.name} />
                <span>{useText(use, text)}</span>
                {openUse && (
                  <Button variant="quiet" onClick={() => openUse(use)}>
                    {text.open}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
        {editable && uses.length > 0 && (
          <p className="prompt-library__none">{text.removeHint(uses.length)}</p>
        )}
      </div>
    </article>
  );
}

function useText(use: PromptUse, text: (typeof messages)["en"]): string {
  const what =
    use.what === "context"
      ? text.inContext
      : use.what === "file"
        ? text.inFile(use.path ?? "")
        : text.inAgent(use.command ?? 0);
  return [
    use.workflow,
    what,
    use.variable !== undefined && text.byVariable(use.variable),
  ]
    .filter(Boolean)
    .join(" · ");
}

function ContextDetail({
  context,
  origin,
  available,
  origins,
}: {
  context: LibraryContext;
  origin: Origin;
  available: Record<string, string>;
  origins: Record<string, Origin>;
}): ReactElement {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  const keep = context.keep !== false;
  return (
    <article className="prompt-library__card" aria-label={context.title}>
      <header className="prompt-library__head">
        <h3 className="prompt-library__plain">{context.title}</h3>
        <OriginTag origin={origin} />
      </header>
      <div className="prompt-library__context">
        <p className="prompt-notice">{context.hint}</p>
        {context.inherited !== undefined && (
          <>
            {(!readOnly || !keep) && context.setKeep && (
              <Checkbox
                label={text.keepProject}
                disabled={readOnly}
                value={keep}
                set={context.setKeep}
              />
            )}
            <div className="prompt-library__inherited">
              <span>{keep ? text.inheritedFirst : text.notReceived}</span>
              {context.inherited.length === 0 ? (
                <em>{text.nothing}</em>
              ) : (
                context.inherited.map((piece, at) => (
                  <span key={at} className="prompt-pieces__chip">
                    {"text" in piece ? text.textChip : pieceName(piece)}
                  </span>
                ))
              )}
            </div>
          </>
        )}
        <PromptPieces
          label={context.title}
          labelHidden
          value={context.pieces}
          prompts={available}
          origins={origins}
          set={context.set}
        />
        {context.notes}
      </div>
    </article>
  );
}

// The dialog naming a new prompt or renaming one, refusing a name the
// server would refuse.
function NameDialog({
  name,
  nameProblem,
  own,
  inherited,
  directory,
  close,
  apply,
}: {
  name?: string;
  nameProblem?: (name: string | undefined, next: string) => string | undefined;
  own: Record<string, string>;
  inherited: Record<string, string>;
  directory: string;
  close: () => void;
  apply: (next: string) => void;
}): ReactElement {
  const text = useMessages(messages);
  const [typed, setTyped] = useState(name ?? "");
  const next = typed.trim();
  const other = Object.keys(own).find(
    (key) => key !== name && promptFile(key) === promptFile(next),
  );
  const problem =
    next === ""
      ? undefined
      : !promptName.test(next)
        ? text.nameRule
        : next !== name && Object.hasOwn(own, next)
          ? text.exists(next)
          : other
            ? text.sameFile(other, promptFile(next))
            : nameProblem?.(name, next);
  const valid = next !== "" && !problem && next !== name;
  return (
    <Dialog
      open
      title={name === undefined ? text.newTitle : text.renameTitle(name)}
      onClose={close}
      footer={
        <>
          <Button onClick={close}>{text.cancel}</Button>
          <Button
            variant="primary"
            disabled={!valid}
            onClick={() => apply(next)}
          >
            {name === undefined ? text.create : text.rename}
          </Button>
        </>
      }
    >
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (valid) apply(next);
        }}
      >
        <Text
          label={text.name}
          value={typed}
          set={setTyped}
          focus
          error={problem}
          hint={
            problem || next === ""
              ? text.nameRule
              : Object.hasOwn(inherited, next) && !Object.hasOwn(own, next)
                ? text.replaces(next)
                : text.exportedTo(`${directory}${promptFile(next)}`)
          }
        />
        {name !== undefined && (
          <p className="prompt-notice">{text.renameUses}</p>
        )}
      </form>
    </Dialog>
  );
}

const messages = defineMessages({
  en: {
    list: (label: string) => `${label}: list`,
    receivedFirst: "Received first by the agents",
    prompts: (n: number) => `Prompts (${n})`,
    ownPrompts: (n: number) => `This workflow's (${n})`,
    fromProject: (n: number) => `From the project (${n})`,
    newPrompt: "New",
    search: "Search a prompt",
    noMatch: "No prompt matches.",
    noPrompt: "No prompt yet.",
    meta: (file: string, size: string, used: string) =>
      `${file} · ${size} characters · ${used}`,
    inheritedMeta: (size: string) => `${size} characters · read as it is`,
    used: (n: number) => `used ${n}×`,
    unused: "unused",
    textChip: "text",
    emptyContext: "nothing",
    back: "Prompts",
    rename: "Rename",
    remove: "Delete",
    inUse: "Remove its uses first.",
    chosen:
      "A variable chooses this prompt by its name: add a prompt with the new name, then change the variable.",
    readAsItIs: "Project prompt, read as it is by this workflow.",
    override: "Replace in this workflow",
    textOf: (name: string) => `Text of ${name}`,
    usedBy: "Used by",
    noUse: "No use: this prompt can be deleted.",
    open: "Open",
    removeHint: (n: number) =>
      n === 1
        ? "Delete is unavailable while the prompt is used: remove its use first."
        : `Delete is unavailable while the prompt is used: remove its ${n} uses first.`,
    inContext: "context",
    inFile: (path: string) => `file ${path}`,
    inAgent: (command: number) => `agent instructions, command ${command}`,
    byVariable: (name: string) => `chosen by the variable ${name}`,
    keepProject: "Keep the project context",
    inheritedFirst: "Project context, received first:",
    notReceived: "Project context, not received:",
    nothing: "nothing",
    newTitle: "New prompt",
    renameTitle: (name: string) => `Rename ${name}`,
    renameUses: "Its uses follow the new name.",
    name: "Name",
    nameRule:
      "A letter, then letters, digits or hyphens, and an optional extension such as .md.",
    exists: (name: string) => `${name} already exists.`,
    sameFile: (other: string, file: string) =>
      `${other} is already written to ${file}.`,
    replaces: (name: string) =>
      `Replaces the project prompt ${name} in this workflow.`,
    exportedTo: (path: string) => `Exported to ${path}.`,
    cancel: "Cancel",
    create: "Create",
  },
  fr: {
    list: (label) => `${label} : liste`,
    receivedFirst: "Reçu en premier par les agents",
    prompts: (n) => `Prompts (${n})`,
    ownPrompts: (n) => `Propres au workflow (${n})`,
    fromProject: (n) => `Du projet (${n})`,
    newPrompt: "Nouveau",
    search: "Rechercher un prompt",
    noMatch: "Aucun prompt ne correspond.",
    noPrompt: "Aucun prompt pour l'instant.",
    meta: (file, size, used) => `${file} · ${size} caractères · ${used}`,
    inheritedMeta: (size) => `${size} caractères · lu tel quel`,
    used: (n) => `utilisé ${n}×`,
    unused: "inutilisé",
    textChip: "texte",
    emptyContext: "rien",
    back: "Prompts",
    rename: "Renommer",
    remove: "Supprimer",
    inUse: "Retirez d'abord ses usages.",
    chosen:
      "Une variable choisit ce prompt par son nom : ajoutez un prompt avec le nouveau nom, puis changez la variable.",
    readAsItIs: "Prompt du projet, lu tel quel par ce workflow.",
    override: "Remplacer dans ce workflow",
    textOf: (name) => `Texte de ${name}`,
    usedBy: "Utilisé par",
    noUse: "Aucun usage : ce prompt peut être supprimé.",
    open: "Ouvrir",
    removeHint: (n) =>
      n === 1
        ? "Supprimer est indisponible tant que le prompt est utilisé : retirez d'abord son usage."
        : `Supprimer est indisponible tant que le prompt est utilisé : retirez d'abord ses ${n} usages.`,
    inContext: "contexte",
    inFile: (path) => `fichier ${path}`,
    inAgent: (command) => `instructions de l'agent, commande ${command}`,
    byVariable: (name) => `choisi par la variable ${name}`,
    keepProject: "Garder le contexte du projet",
    inheritedFirst: "Contexte du projet, reçu en premier :",
    notReceived: "Contexte du projet, non reçu :",
    nothing: "rien",
    newTitle: "Nouveau prompt",
    renameTitle: (name) => `Renommer ${name}`,
    renameUses: "Ses usages suivent le nouveau nom.",
    name: "Nom",
    nameRule:
      "Une lettre, puis des lettres, chiffres ou tirets, et une extension facultative comme .md.",
    exists: (name) => `${name} existe déjà.`,
    sameFile: (other, file) => `${other} est déjà écrit dans ${file}.`,
    replaces: (name) =>
      `Remplace le prompt du projet ${name} dans ce workflow.`,
    exportedTo: (path) => `Exporté dans ${path}.`,
    cancel: "Annuler",
    create: "Créer",
  },
});
