import { createContext, useContext, useId, useState } from "react";
import type { ReactElement, ReactNode } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { Dialog } from "../../../design-system/src/components/Dialog";
import { Picker } from "../../../design-system/src/components/Picker";
import { Checkbox } from "../parts/field";
import { ReadOnlyContext } from "../parts/read-only";
import { OriginTag, type Origin } from "./origin";
import { characters, PromptPieces } from "./prompt-pieces";
import { pieceName, pieceVariables, type PromptPiece } from "./pieces";
import { usePromptVariables } from "./project";
import {
  currentLocale,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./prompts.css";

// The context a job inherits, layer by layer, and whether each layer keeps
// what comes before it.
export interface ContextLayers {
  project: PromptPiece[];
  workflow: { pieces: PromptPiece[]; keep: boolean };
  step?: { name: string; pieces: PromptPiece[]; keep: boolean };
}

// Where the "Edit" links of inherited layers lead.
export interface PromptLinks {
  project?: () => void;
  workflow?: () => void;
  step?: (name: string) => void;
}

export const PromptLinksContext = createContext<PromptLinks>({});

// The limit of a prompt as a command receives it, in bytes.
const maxPromptBytes = 65536;

interface Chunk {
  origin: Origin;
  name?: string;
  label: string;
  text: string;
}

// The prompt after the brief, from the project's context to the agent's own
// instructions: inherited layers read only, the job's context and the
// agent's instructions edited in place, and the whole prompt on demand.
export function AgentContext({
  layers,
  job,
  context,
  keep,
  setContext,
  instructions,
  setInstructions,
  prompts,
  origins,
}: {
  layers: ContextLayers;
  job: string;
  context: PromptPiece[];
  keep: boolean;
  setContext: (patch: {
    context?: PromptPiece[];
    inheritContext?: boolean;
  }) => void;
  instructions: PromptPiece[];
  setInstructions: (pieces: PromptPiece[]) => void;
  prompts: Record<string, string>;
  origins: Record<string, Origin>;
}): ReactElement {
  const text = useMessages(messages);
  const links = useContext(PromptLinksContext);
  const readOnly = useContext(ReadOnlyContext);
  const [whole, showWhole] = useState(false);
  const id = useId();
  const variables = usePromptVariables();
  // The arm shown of each experiment that chooses prompts, the first unless
  // another is picked.
  const [picked, pick] = useState<Record<string, string>>({});
  // Each layer is received unless a later one starts from its own.
  const stepKeeps = layers.step?.keep ?? true;
  const received = {
    project: keep && stepKeeps && layers.workflow.keep,
    workflow: keep && stepKeeps,
    step: keep,
  };
  const promptBody = (name: string | undefined) =>
    name !== undefined && Object.hasOwn(prompts, name) ? prompts[name] : "";
  const experiments = new Map<string, string[]>();
  for (const name of pieceVariables([
    ...(received.project ? layers.project : []),
    ...(received.workflow ? layers.workflow.pieces : []),
    ...(received.step ? (layers.step?.pieces ?? []) : []),
    ...context,
    ...instructions,
  ])) {
    const variable = Object.hasOwn(variables, name)
      ? variables[name]
      : undefined;
    if (typeof variable === "object") {
      const arms = experiments.get(variable.experiment) ?? [];
      experiments.set(
        variable.experiment,
        [...new Set([...arms, ...Object.keys(variable.arms)])].sort(),
      );
    }
  }
  // An incomplete draft may lack a value. Never substitute another arm.
  const selectedArm = (name: string) => {
    const arms = experiments.get(name) ?? [];
    return arms.includes(picked[name]) ? picked[name] : arms[0];
  };
  const pieceText = (piece: PromptPiece) => {
    if ("text" in piece) return piece.text;
    if ("prompt" in piece) return promptBody(piece.prompt);
    if (!Object.hasOwn(variables, piece.variable)) return "";
    const variable = variables[piece.variable];
    return promptBody(
      typeof variable === "string"
        ? variable
        : variable.arms[selectedArm(variable.experiment)],
    );
  };
  const chunk = (origin: Origin, piece: PromptPiece, name?: string): Chunk => ({
    origin,
    name,
    label: "text" in piece ? text.textPiece : pieceName(piece),
    text: pieceText(piece),
  });
  const chunks: Chunk[] = [
    ...(received.project
      ? layers.project.map((piece) => chunk("project", piece))
      : []),
    ...(received.workflow
      ? layers.workflow.pieces.map((piece) => chunk("workflow", piece))
      : []),
    ...(received.step && layers.step
      ? layers.step.pieces.map((piece) =>
          chunk("step", piece, layers.step!.name),
        )
      : []),
    ...context.map((piece) => chunk("job", piece, job)),
    ...instructions.map((piece) => chunk("agent", piece)),
  ];
  const full = chunks
    .map((one, at) =>
      at < chunks.length - 1 ? `${one.text.replace(/\n+$/, "")}\n\n` : one.text,
    )
    .join("");
  const bytes = new TextEncoder().encode(full).length;

  const inherited = (
    origin: Origin,
    pieces: PromptPiece[],
    isReceived: boolean,
    why: string,
    edit?: () => void,
    name?: string,
  ): ReactNode => (
    <div className="agent-context__layer">
      <div className="agent-context__head">
        <OriginTag origin={origin} name={name} />
        <span>{isReceived ? text.inherited : why}</span>
        {edit && !readOnly && (
          <Button variant="quiet" onClick={edit}>
            {text.edit}
          </Button>
        )}
      </div>
      {pieces.length === 0 ? (
        <p className="agent-context__nothing">{text.nothing}</p>
      ) : (
        <ul
          className={`agent-context__inherited${isReceived ? "" : " agent-context__inherited--dropped"}`}
        >
          {pieces.map((piece, at) => (
            <li key={at}>
              <code>{"text" in piece ? text.textPiece : pieceName(piece)}</code>
              <span>{text.size(characters(pieceText(piece)))}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );

  return (
    <section className="agent-context" aria-label={text.receives}>
      <h4>{text.receives}</h4>
      <p className="agent-context__nothing">{text.brief}</p>
      {inherited(
        "project",
        layers.project,
        received.project,
        text.dropped,
        links.project,
      )}
      {inherited(
        "workflow",
        layers.workflow.pieces,
        received.workflow,
        text.dropped,
        links.workflow,
      )}
      {layers.step &&
        inherited(
          "step",
          layers.step.pieces,
          received.step,
          text.dropped,
          links.step && (() => links.step!(layers.step!.name)),
          layers.step.name,
        )}
      <div className="agent-context__layer">
        <div className="agent-context__head">
          <OriginTag origin="job" name={job} />
          <span>{text.jobContext}</span>
        </div>
        {(!readOnly || !keep) && (
          <Checkbox
            disabled={readOnly}
            label={text.keep}
            value={keep}
            set={(next) =>
              setContext({
                context: context.length ? context : undefined,
                inheritContext: next ? undefined : false,
              })
            }
          />
        )}
        <PromptPieces
          label={text.jobContextLabel(job)}
          labelHidden
          value={context}
          prompts={prompts}
          origins={origins}
          set={(pieces) =>
            setContext({
              context: pieces.length ? pieces : undefined,
              inheritContext: keep ? undefined : false,
            })
          }
        />
      </div>
      <div className="agent-context__layer">
        <div className="agent-context__head">
          <OriginTag origin="agent" />
          <span>{text.ownInstructions}</span>
        </div>
        <PromptPieces
          label={text.instructions}
          labelHidden
          value={instructions}
          prompts={prompts}
          origins={origins}
          set={setInstructions}
          rich
        />
      </div>
      <div className="agent-context__total">
        {[...experiments].map(([name, arms]) => (
          <span key={name} className="agent-context__arm">
            <label htmlFor={`${id}-${name}`}>{text.arm(name)}</label>
            <Picker
              id={`${id}-${name}`}
              value={selectedArm(name) ?? ""}
              onValueChange={(arm) => pick({ ...picked, [name]: arm })}
              options={arms.map((arm) => ({ value: arm, label: arm }))}
            />
          </span>
        ))}
        <strong>{text.total(characters(full))}</strong>
        <span className="agent-context__bar" aria-hidden="true">
          <i
            style={{
              width: `${Math.min(100, Math.max(1, (bytes / maxPromptBytes) * 100))}%`,
            }}
          />
        </span>
        <span
          className={bytes > maxPromptBytes ? "agent-context__over" : undefined}
        >
          {text.limit(
            (bytes / 1024).toLocaleString(currentLocale(), {
              maximumFractionDigits: 1,
            }),
          )}
        </span>
        <Button onClick={() => showWhole(true)}>{text.whole}</Button>
      </div>
      {whole && (
        <Dialog
          open
          title={text.wholeTitle}
          description={text.wholeHint}
          onClose={() => showWhole(false)}
          footer={
            <>
              <Button onClick={() => void navigator.clipboard?.writeText(full)}>
                {text.copy}
              </Button>
              <Button variant="primary" onClick={() => showWhole(false)}>
                {text.close}
              </Button>
            </>
          }
        >
          <div className="agent-context__whole">
            {chunks.map((one, at) => (
              <section
                key={at}
                className={`agent-context__chunk agent-context__chunk--${one.origin}`}
              >
                <div className="agent-context__chunk-head">
                  <OriginTag origin={one.origin} name={one.name} />
                  <code>{one.label}</code>
                  <span>{text.size(characters(one.text))}</span>
                </div>
                <pre>{one.text}</pre>
              </section>
            ))}
          </div>
        </Dialog>
      )}
    </section>
  );
}

const messages = defineMessages({
  en: {
    receives: "What the agent receives",
    brief:
      "ordos introduces the job in English before the prompt. This brief covers the workflow, step, element, inputs and access. It does not count towards the 64 KiB limit.",
    inherited: "inherited",
    dropped: "not received: a later level does not keep the inherited context",
    edit: "Edit",
    nothing: "nothing",
    textPiece: "text",
    size: (count: string) => `${count} characters`,
    jobContext: "context of the job, for all its agents",
    jobContextLabel: (job: string) => `Context of job ${job}`,
    keep: "Keep the inherited context",
    ownInstructions: "its instructions, in order",
    instructions: "Instructions",
    total: (count: string) => `${count} characters in all`,
    limit: (kib: string) => `${kib} KiB of 64 KiB`,
    arm: (experiment: string) => `Shown for the arm of ${experiment}`,
    whole: "Show the whole prompt",
    wholeTitle: "Whole prompt of the agent",
    wholeHint:
      "The agent receives this text after the job brief. A blank line separates the pieces.",
    copy: "Copy the text",
    close: "Close",
  },
  fr: {
    receives: "Ce que reçoit l'agent",
    brief:
      "Avant le prompt, ordos présente le job en anglais. Cette présentation couvre le workflow, l'étape, l'élément, les entrées et les accès. Elle ne compte pas dans la limite de 64 Kio.",
    inherited: "hérité",
    dropped: "non reçu : un niveau suivant ne garde pas le contexte hérité",
    edit: "Modifier",
    nothing: "rien",
    textPiece: "texte",
    size: (count) => `${count} caractères`,
    jobContext: "contexte du job, pour tous ses agents",
    jobContextLabel: (job) => `Contexte du job ${job}`,
    keep: "Garder le contexte hérité",
    ownInstructions: "ses instructions, dans l'ordre",
    instructions: "Instructions",
    total: (count) => `${count} caractères au total`,
    limit: (kib) => `${kib} Kio sur 64 Kio`,
    arm: (experiment) => `Montré pour le bras de ${experiment}`,
    whole: "Voir le prompt complet",
    wholeTitle: "Prompt complet de l'agent",
    wholeHint:
      "L'agent reçoit ce texte après la présentation du job. Une ligne vide sépare les morceaux.",
    copy: "Copier le texte",
    close: "Fermer",
  },
});
