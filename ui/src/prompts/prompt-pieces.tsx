import { useContext, useId, useState } from "react";
import type { ReactElement, ReactNode } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { Picker } from "../../../design-system/src/components/Picker";
import { IconButton } from "../../../design-system/src/components/IconButton";
import {
  ChevronDown,
  ChevronUp,
  Close,
  Expand,
  Plus,
} from "../../../design-system/src/components/icons";
import { Checkbox } from "../parts/field";
import { ReadOnlyContext } from "../parts/read-only";
import { PromptEditor } from "./editor";
import { OriginTag, type Origin } from "./origin";
import { pieceName, type PromptPiece } from "./pieces";
import { usePromptVariables } from "./project";
import { variableValues } from "../pages/definitions-variable-set";
import type { Variable } from "../pages/definitions-variable-set";
import {
  currentLocale,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./prompts.css";

// A number of characters, as the interface shows sizes.
export function characters(text: string): string {
  return text.length.toLocaleString(currentLocale());
}

// Agent instructions in pieces, joined in order by a blank line: text, or a
// prompt of the workflow or of the project, chosen by its name or by a
// variable. Each piece is a row that moves by its handle or its arrows; rich
// pieces of text are written in the Markdown editor.
export function PromptPieces({
  label,
  value,
  set,
  prompts,
  origins = {},
  rich = false,
  labelHidden = false,
  intro,
}: {
  label: string;
  value: PromptPiece[];
  set: (value: PromptPiece[]) => void;
  prompts: Record<string, string>;
  // Where each named prompt comes from, shown beside its name.
  origins?: Record<string, Origin>;
  rich?: boolean;
  // The label names the group for assistive technology only, a heading
  // naming it on the page.
  labelHidden?: boolean;
  // Shown between the label and the pieces.
  intro?: ReactNode;
}): ReactElement {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  const id = useId();
  const [dragged, setDragged] = useState<number>();
  const [shown, setShown] = useState<number>();
  const names = Object.keys(prompts).sort((a, b) => a.localeCompare(b));
  const variables = usePromptVariables();
  const variableNames = Object.keys(variables).sort((a, b) =>
    a.localeCompare(b),
  );
  const replace = (at: number, piece: PromptPiece) =>
    set(value.map((one, index) => (index === at ? piece : one)));
  function move(from: number, to: number): void {
    if (from === to || to < 0 || to >= value.length) return;
    const next = [...value];
    const [piece] = next.splice(from, 1);
    next.splice(to, 0, piece);
    set(next);
  }
  let texts = 0;
  return (
    <div className="prompt-pieces" role="group" aria-labelledby={id}>
      <span className={labelHidden ? "ds-visually-hidden" : "grp__k"} id={id}>
        {label}
      </span>
      {intro}
      <ol>
        {value.map((piece, at) => {
          const n = at + 1;
          const named = "prompt" in piece;
          if ("text" in piece) texts++;
          const body = named
            ? prompts[piece.prompt]
            : "text" in piece
              ? piece.text
              : undefined;
          const known = !named || Object.hasOwn(prompts, piece.prompt);
          return (
            <li
              key={at}
              className={`prompt-piece${dragged === at ? " prompt-piece--dragged" : ""}`}
              onDragOver={(event) => {
                if (dragged !== undefined) event.preventDefault();
              }}
              onDrop={(event) => {
                event.preventDefault();
                if (dragged !== undefined) move(dragged, at);
                setDragged(undefined);
              }}
            >
              <div className="prompt-piece__row">
                {!readOnly && value.length > 1 && (
                  <span
                    className="prompt-piece__grip"
                    draggable
                    title={text.drag}
                    aria-hidden="true"
                    onDragStart={(event) => {
                      event.dataTransfer.setData("text/plain", String(at));
                      event.dataTransfer.effectAllowed = "move";
                      setDragged(at);
                    }}
                    onDragEnd={() => setDragged(undefined)}
                  >
                    ⋮⋮
                  </span>
                )}
                <span className="prompt-piece__n">{n}.</span>
                {named ? (
                  <>
                    <Picker
                      id={`${id}-prompt-${at}`}
                      className="prompt-piece__name"
                      aria-label={text.namedOf(label, n)}
                      disabled={readOnly}
                      value={piece.prompt}
                      onValueChange={(prompt) => replace(at, { prompt })}
                      options={[...new Set(["", ...names, piece.prompt])].map(
                        (name) => ({
                          value: name,
                          label:
                            name === ""
                              ? text.choose
                              : Object.hasOwn(prompts, name)
                                ? name
                                : text.unknown(name),
                        }),
                      )}
                    />
                    {Object.hasOwn(origins, piece.prompt) && (
                      <OriginTag origin={origins[piece.prompt]} />
                    )}
                  </>
                ) : "variable" in piece ? (
                  <>
                    <span className="prompt-piece__kind">
                      {text.variableKind}
                    </span>
                    <Picker
                      id={`${id}-variable-${at}`}
                      className="prompt-piece__name"
                      aria-label={text.variableOf(label, n)}
                      disabled={readOnly}
                      value={piece.variable}
                      onValueChange={(variable) => replace(at, { variable })}
                      options={[
                        ...new Set([...variableNames, piece.variable]),
                      ].map((name) => ({
                        value: name,
                        label: Object.hasOwn(variables, name)
                          ? name
                          : text.unknown(name),
                      }))}
                    />
                  </>
                ) : (
                  <span className="prompt-piece__kind">{text.textKind}</span>
                )}
                {known && !("variable" in piece) && (
                  <span className="prompt-piece__size">
                    {text.size(characters(body ?? ""))}
                  </span>
                )}
                <span className="prompt-piece__tools">
                  {named && known && (
                    <IconButton
                      label={shown === at ? text.fold(n) : text.show(n)}
                      aria-pressed={shown === at}
                      onClick={() => setShown(shown === at ? undefined : at)}
                    >
                      <Expand size={14} />
                    </IconButton>
                  )}
                  {!readOnly && value.length > 1 && (
                    <>
                      <IconButton
                        label={text.up(label, n)}
                        disabled={at === 0}
                        onClick={() => move(at, at - 1)}
                      >
                        <ChevronUp size={14} />
                      </IconButton>
                      <IconButton
                        label={text.down(label, n)}
                        disabled={at === value.length - 1}
                        onClick={() => move(at, at + 1)}
                      >
                        <ChevronDown size={14} />
                      </IconButton>
                    </>
                  )}
                  {!readOnly && (
                    <IconButton
                      label={text.remove(label, n)}
                      onClick={() =>
                        set(value.filter((_, index) => index !== at))
                      }
                    >
                      <Close size={14} />
                    </IconButton>
                  )}
                </span>
              </div>
              {named ? (
                <p
                  className={`prompt-piece__peek${shown === at ? " prompt-piece__peek--open" : ""}`}
                >
                  {known
                    ? body || text.empty
                    : piece.prompt
                      ? text.missing
                      : text.chooseHint}
                </p>
              ) : "variable" in piece ? (
                Object.hasOwn(variables, piece.variable) ? (
                  <PromptChoices
                    variable={variables[piece.variable]}
                    prompts={prompts}
                  />
                ) : (
                  <p className="prompt-piece__peek">{text.noVariable}</p>
                )
              ) : rich ? (
                <PromptEditor
                  label={texts === 1 ? undefined : text.textOf(label, n)}
                  readOnly={readOnly}
                  body={piece.text}
                  set={(next) => replace(at, { text: next })}
                  compact
                />
              ) : (
                <textarea
                  aria-label={text.textOf(label, n)}
                  rows={3}
                  value={piece.text}
                  readOnly={readOnly}
                  spellCheck={false}
                  onChange={(event) =>
                    replace(at, { text: event.target.value })
                  }
                />
              )}
            </li>
          );
        })}
      </ol>
      {value.length === 0 && <p className="prompt-pieces__none">{text.none}</p>}
      {!readOnly && (
        <div className="prompt-pieces__adds">
          <Button
            type="button"
            variant="quiet"
            icon={<Plus size={14} />}
            onClick={() => set([...value, { prompt: names[0] ?? "" }])}
          >
            {text.addNamed}
          </Button>
          {variableNames.length > 0 && (
            <Button
              type="button"
              variant="quiet"
              icon={<Plus size={14} />}
              onClick={() => set([...value, { variable: variableNames[0] }])}
            >
              {text.addVariable}
            </Button>
          )}
          <Button
            type="button"
            variant="quiet"
            icon={<Plus size={14} />}
            onClick={() => set([...value, { text: "" }])}
          >
            {text.addText}
          </Button>
        </div>
      )}
    </div>
  );
}

// The prompts a variable chooses: one, or one per arm of its experiment.
function PromptChoices({
  variable,
  prompts,
}: {
  variable: Variable;
  prompts: Record<string, string>;
}): ReactElement {
  const text = useMessages(messages);
  return (
    <ul className="prompt-piece__choices">
      {typeof variable !== "string" && (
        <li>{text.experiment(variable.experiment)}</li>
      )}
      {variableValues(variable).map(({ arm, value }) => (
        <li key={arm ?? ""}>
          {arm !== undefined && <span>{arm}</span>}
          <code>{value}</code>
          {Object.hasOwn(prompts, value) ? (
            <span className="prompt-piece__size">
              {text.size(characters(prompts[value]))}
            </span>
          ) : (
            <span className="ds-field__error">{text.missing}</span>
          )}
        </li>
      ))}
    </ul>
  );
}

// The pieces of a context, named prompts by name and text by its start.
export function ContextSummary({
  pieces,
  label,
}: {
  pieces: PromptPiece[];
  label: string;
}): ReactElement | null {
  const text = useMessages(messages);
  if (!pieces.length) return null;
  return (
    <p className="prompt-pieces__received">
      <span>{label}</span>
      {pieces.map((piece, at) => (
        <span key={at} className="prompt-pieces__chip">
          {"text" in piece ? text.textChip(piece.text) : pieceName(piece)}
        </span>
      ))}
    </p>
  );
}

// The context a step adds for its agents, after the inherited one unless it
// starts again from its own.
export function ContextField({
  inherited,
  value,
  inheritContext,
  prompts,
  origins,
  change,
}: {
  inherited: PromptPiece[];
  value?: PromptPiece[];
  inheritContext?: boolean;
  prompts: Record<string, string>;
  origins?: Record<string, Origin>;
  change: (patch: {
    context?: PromptPiece[];
    inheritContext?: boolean;
  }) => void;
}): ReactElement {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  const keep = inheritContext !== false;
  return (
    <div className="prompt-context">
      <PromptPieces
        label={text.context}
        value={value ?? []}
        prompts={prompts}
        origins={origins}
        set={(context) =>
          change({
            context: context.length ? context : undefined,
            inheritContext,
          })
        }
        intro={
          <>
            <p className="prompt-notice">{text.contextHint}</p>
            {(inherited.length > 0 || !keep) && (
              <>
                <ContextSummary
                  pieces={inherited}
                  label={keep ? text.inheritedBefore : text.inheritedDropped}
                />
                {(!readOnly || !keep) && (
                  <Checkbox
                    disabled={readOnly}
                    label={text.keepInherited}
                    value={keep}
                    set={(next) =>
                      change({
                        context: value,
                        inheritContext: next ? undefined : false,
                      })
                    }
                  />
                )}
              </>
            )}
          </>
        }
      />
    </div>
  );
}

const messages = defineMessages({
  en: {
    namedOf: (label: string, n: number) => `${label} ${n}: named prompt`,
    textOf: (label: string, n: number) => `${label} ${n}: text`,
    textKind: "Text",
    variableKind: "Chosen by the variable",
    variableOf: (label: string, n: number) => `${label} ${n}: variable`,
    noVariable: "The definitions have no variable of this name.",
    experiment: (name: string) => `One prompt per arm of ${name}:`,
    choose: "Choose a prompt",
    chooseHint: "Choose a prompt of the workflow or of the project.",
    unknown: (name: string) => `${name} (not found)`,
    missing: "No prompt of the workflow or of the project has this name.",
    empty: "This prompt is empty.",
    size: (count: string) => `${count} characters`,
    show: (n: number) => `Show all of piece ${n}`,
    fold: (n: number) => `Fold piece ${n}`,
    drag: "Drag to move",
    up: (label: string, n: number) => `Move ${label.toLowerCase()} ${n} up`,
    down: (label: string, n: number) => `Move ${label.toLowerCase()} ${n} down`,
    remove: (label: string, n: number) => `Remove ${label.toLowerCase()} ${n}`,
    none: "Nothing yet.",
    addNamed: "Named prompt",
    addVariable: "Prompt chosen by a variable",
    addText: "Text",
    textChip: (body: string) =>
      `Text: ${body.length > 40 ? `${body.slice(0, 40)}…` : body || "empty"}`,
    context: "Agent context",
    contextHint:
      "Every agent command receives the context before its own prompt.",
    inheritedBefore: "Inherited, placed first:",
    inheritedDropped: "Not received:",
    keepInherited: "Keep the inherited context",
  },
  fr: {
    namedOf: (label, n) => `${label} ${n} : prompt nommé`,
    textOf: (label, n) => `${label} ${n} : texte`,
    textKind: "Texte",
    variableKind: "Choisi par la variable",
    variableOf: (label, n) => `${label} ${n} : variable`,
    noVariable: "Les définitions n'ont pas de variable de ce nom.",
    experiment: (name) => `Un prompt par bras de ${name} :`,
    choose: "Choisir un prompt",
    chooseHint: "Choisissez un prompt du workflow ou du projet.",
    unknown: (name) => `${name} (introuvable)`,
    missing: "Aucun prompt du workflow ou du projet ne porte ce nom.",
    empty: "Ce prompt est vide.",
    size: (count) => `${count} caractères`,
    show: (n) => `Afficher tout le morceau ${n}`,
    fold: (n) => `Replier le morceau ${n}`,
    drag: "Glisser pour déplacer",
    up: (label, n) => `Monter ${label.toLowerCase()} ${n}`,
    down: (label, n) => `Descendre ${label.toLowerCase()} ${n}`,
    remove: (label, n) => `Retirer ${label.toLowerCase()} ${n}`,
    none: "Rien pour l'instant.",
    addNamed: "Prompt nommé",
    addVariable: "Prompt choisi par une variable",
    addText: "Texte",
    textChip: (body) =>
      `Texte : ${body.length > 40 ? `${body.slice(0, 40)}…` : body || "vide"}`,
    context: "Contexte des agents",
    contextHint:
      "Chaque commande d'agent reçoit le contexte avant son propre prompt.",
    inheritedBefore: "Hérité, placé en premier :",
    inheritedDropped: "Non reçu :",
    keepInherited: "Garder le contexte hérité",
  },
});
