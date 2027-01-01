import { ReadOnlyContext } from "../parts/read-only";
import { Button } from "../../../design-system/src/components/Button";
import { useContext, useState } from "react";
import type { ReactElement, ReactNode } from "react";
import { Checkbox, Choice, TextArea } from "../parts/field";
import { AgentContext, type ContextLayers } from "./agent-context";
import type { Origin } from "./origin";
import {
  ordoswCommands,
  type JobDraft,
  type JobInstruction,
} from "../pages/workflow-draft";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

/** Each command owns its execution mode and, for an agent, its instructions. */
export function JobPrompt({
  job,
  write,
  prompts = {},
  origins = {},
  layers = { project: [], workflow: { pieces: [], keep: true } },
}: {
  job: JobDraft;
  // The prompts the workflow reads, by name, and where each comes from.
  prompts?: Record<string, string>;
  origins?: Record<string, Origin>;
  // The context the job inherits, layer by layer.
  layers?: ContextLayers;
  write: (job: Partial<JobDraft>) => void;
}): ReactElement {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  const items = job.sequence;
  const [selected, select] = useState(items[0]?.id);
  const [saved, save] = useState<Record<string, JobInstruction>>({});
  const current = items.find((item) => item.id === selected) ?? items[0];
  const at = items.indexOf(current);
  const commit = (sequence: JobInstruction[]) => write({ sequence });
  const update = (patch: Partial<JobInstruction>) =>
    commit(
      items.map((item) =>
        item.id === current.id ? { ...item, ...patch } : item,
      ),
    );
  function add(kind: "cmd" | "agent") {
    const item: JobInstruction = {
      id: crypto.randomUUID(),
      type: kind,
      command: "",
      ...(kind === "agent"
        ? {
            prompt: [{ text: "" }],
            input: "stdin",
          }
        : {}),
    };
    commit([...items, item]);
    select(item.id);
  }
  function move(offset: number) {
    const next = [...items];
    [next[at], next[at + offset]] = [next[at + offset], next[at]];
    commit(next);
  }
  return (
    <section className="job-prompt" aria-label={text.execution}>
      <h2>{text.sequence}</h2>
      <p className="prompt-notice">{text.sequenceNotice}</p>
      <ol className="command-sequence">
        {items.map((item, i) => (
          <li key={item.id}>
            <button
              type="button"
              aria-pressed={item.id === current?.id}
              aria-label={(readOnly ? text.viewCommand : text.editCommand)(
                i + 1,
                item.type === "agent"
                  ? text.agentKind
                  : item.type === "cmd"
                    ? text.shellKind
                    : item.type,
              )}
              onClick={() => select(item.id)}
            >
              <span className="command-number">{i + 1}</span>
              <strong>
                {item.type === "agent"
                  ? text.agent
                  : item.type === "cmd"
                    ? text.shell
                    : `ordosw ${item.type}`}
              </strong>
              <span className="command-summary">
                {item.command || text.configure}
              </span>
            </button>
          </li>
        ))}
      </ol>
      {!readOnly && (
        <div className="prompt-actions">
          <Button type="button" onClick={() => add("cmd")}>
            {text.addCommand}
          </Button>
          <Button type="button" onClick={() => add("agent")}>
            {text.addAgent}
          </Button>
        </div>
      )}
      {current && (
        <div className="command-detail">
          <h3>{text.command(at + 1)}</h3>
          <fieldset disabled={readOnly}>
            <div className="job-kind" aria-label={text.commandType(at + 1)}>
              <button
                type="button"
                aria-pressed={current.type !== "agent"}
                onClick={() => {
                  if (current.type === "agent") {
                    save({ ...saved, [current.id]: current });
                    update({
                      type: "cmd",
                      prompt: undefined,
                      input: undefined,
                      tokens: undefined,
                    });
                  }
                }}
              >
                <strong>{text.shellCommand}</strong>
                <span>{text.shellHint}</span>
              </button>
              <button
                type="button"
                aria-pressed={current.type === "agent"}
                onClick={() => {
                  if (current.type !== "agent")
                    update(
                      saved[current.id]
                        ? { ...saved[current.id], command: current.command }
                        : {
                            type: "agent",
                            prompt: current.prompt ?? [{ text: "" }],
                            input: "stdin",
                          },
                    );
                }}
              >
                <strong>{text.aiAgent}</strong>
                <span>{text.aiAgentHint}</span>
              </button>
            </div>
            {current.type !== "agent" ? (
              <>
                <Choice
                  label={text.commandLabel}
                  width="medium"
                  value={current.type}
                  options={["cmd", ...ordoswCommands]}
                  optionLabel={(value) =>
                    value === "cmd" ? text.shellRun : `ordosw ${value}`
                  }
                  set={(type) =>
                    update({ type: type as JobInstruction["type"] })
                  }
                />
                <TextArea
                  label={text.command(at + 1)}
                  value={current.command}
                  rows={5}
                  set={(command) => update({ command })}
                />
              </>
            ) : (
              <>
                <TextArea
                  label={text.launchCommand}
                  rows={3}
                  value={current.command}
                  set={(command) => update({ command })}
                  placeholder={text.launchPlaceholder}
                />
              </>
            )}
          </fieldset>
          {current.type === "agent" && (
            <AgentContext
              layers={layers}
              job={job.name}
              context={job.context ?? []}
              keep={job.inheritContext !== false}
              setContext={write}
              instructions={current.prompt ?? []}
              setInstructions={(prompt) => update({ prompt })}
              prompts={prompts}
              origins={origins}
            />
          )}
          {current.type === "agent" && (
            <fieldset disabled={readOnly}>
              <Choice
                label={text.inputLabel}
                width="medium"
                value={current.input ?? "stdin"}
                options={["stdin", "env", "acp"]}
                optionLabel={(value) =>
                  text[value as NonNullable<JobInstruction["input"]>]
                }
                set={(input) =>
                  update({ input: input as JobInstruction["input"] })
                }
              />
              {current.input === "acp" && (
                <>
                  <p className="prompt-notice">{text.acpNotice}</p>
                  <Checkbox
                    label={text.tokens}
                    hint={text.tokensHint}
                    value={current.tokens ?? false}
                    set={(tokens) => update({ tokens })}
                  />
                </>
              )}
              {current.input === "env" && (
                <p className="prompt-notice">
                  {text.envNotice(
                    <code>ORDOS_PROMPT</code>,
                    <code>{"{{prompt}}"}</code>,
                  )}
                </p>
              )}
            </fieldset>
          )}
          {!readOnly && (
            <div className="prompt-actions">
              <Button
                type="button"
                disabled={at === 0}
                onClick={() => move(-1)}
              >
                {text.moveUp(at + 1)}
              </Button>
              <Button
                type="button"
                disabled={at === items.length - 1}
                onClick={() => move(1)}
              >
                {text.moveDown(at + 1)}
              </Button>
              <Button
                type="button"
                onClick={() => {
                  commit(items.filter((item) => item.id !== current.id));
                  select(items[at - 1]?.id);
                }}
              >
                {text.remove(at + 1)}
              </Button>
            </div>
          )}
        </div>
      )}
    </section>
  );
}

const messages = defineMessages({
  en: {
    execution: "Job execution",
    sequence: "Command sequence",
    sequenceNotice:
      "Commands run from top to bottom in this job. Mix shell commands and agents; each agent has its own instructions.",
    editCommand: (number: number, kind: string) =>
      `Edit command ${number}, ${kind}`,
    viewCommand: (number: number, kind: string) =>
      `Show command ${number}, ${kind}`,
    agentKind: "agent",
    shellKind: "shell",
    agent: "✦ Agent",
    shell: "⌘ Shell",
    configure: "Configure command",
    addCommand: "Add command",
    addAgent: "Add agent",
    command: (number: number) => `Command ${number}`,
    commandType: (number: number) => `Command ${number} type`,
    shellCommand: "⌘ Shell command",
    shellHint: "Run a script or a tool",
    aiAgent: "✦ AI agent",
    aiAgentHint: "Give instructions to this command",
    commandLabel: "Command",
    shellRun: "Shell (run)",
    launchCommand: "Agent launch command",
    launchPlaceholder: "Command provided by your agent image",
    inputLabel: "How does the command receive its instructions?",
    stdin: "Standard input (stdin)",
    env: "Environment (ORDOS_PROMPT)",
    acp: "Agent Client Protocol (ACP)",
    acpNotice:
      "The agent communicates over standard input and output using ACP. ordos sends instructions, approves permission requests and records the conversation.",
    tokens: "Count its tokens",
    tokensHint:
      "ordos counts tokens reported by the agent over ACP. Some agents omit usage data. To avoid double counting, do not report the same tokens with ordosw tokens.",
    envNotice: (variable: ReactNode, placeholder: ReactNode) => (
      <>
        ordos supplies {variable} to this command. Use {placeholder} to
        pass the instructions as one argument.
      </>
    ),
    moveUp: (number: number) => `Move command ${number} up`,
    moveDown: (number: number) => `Move command ${number} down`,
    remove: (number: number) => `Remove command ${number}`,
  },
  fr: {
    execution: "Exécution du job",
    sequence: "Séquence de commandes",
    sequenceNotice:
      "Les commandes de ce job s'exécutent de haut en bas. Combinez commandes shell et agents ; chaque agent a ses propres instructions.",
    editCommand: (number, kind) => `Modifier la commande ${number}, ${kind}`,
    viewCommand: (number, kind) => `Voir la commande ${number}, ${kind}`,
    agentKind: "agent",
    shellKind: "shell",
    agent: "✦ Agent",
    shell: "⌘ Shell",
    configure: "Configurer la commande",
    addCommand: "Ajouter une commande",
    addAgent: "Ajouter un agent",
    command: (number) => `Commande ${number}`,
    commandType: (number) => `Type de la commande ${number}`,
    shellCommand: "⌘ Commande shell",
    shellHint: "Exécuter un script ou un outil",
    aiAgent: "✦ Agent IA",
    aiAgentHint: "Donner des instructions à cette commande",
    commandLabel: "Commande",
    shellRun: "Shell (run)",
    launchCommand: "Commande de lancement de l'agent",
    launchPlaceholder: "Commande fournie par votre image d'agent",
    inputLabel: "Comment la commande reçoit-elle ses instructions ?",
    stdin: "Entrée standard (stdin)",
    env: "Environnement (ORDOS_PROMPT)",
    acp: "Agent Client Protocol (ACP)",
    acpNotice:
      "La commande lance un agent qui parle ACP sur son entrée et sa sortie standard. ordos lui envoie les instructions, accepte ce qu'il demande à faire et conserve la conversation.",
    tokens: "Compter ses tokens",
    tokensHint:
      "ordos ajoute au run les tokens que l'agent envoie par ACP. Tous les agents ne les envoient pas. Ne les déclarez pas aussi avec ordosw tokens.",
    envNotice: (variable, placeholder) => (
      <>
        ordos fournit {variable} à cette commande. Utilisez {placeholder}{" "}
        pour transmettre les instructions en un seul argument.
      </>
    ),
    moveUp: (number) => `Monter la commande ${number}`,
    moveDown: (number) => `Descendre la commande ${number}`,
    remove: (number) => `Retirer la commande ${number}`,
  },
});
