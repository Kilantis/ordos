import { Fragment, useContext, useState } from "react";
import { Button } from "../../../design-system/src/components/Button";
import type { Origin } from "../prompts/origin";
import { ReadOnlyContext } from "../parts/read-only";
import type { ReactElement } from "react";
import type { Pair } from "./workflow-draft";
import { filePieces, fileValue } from "./workflow-draft";
import type { FileValue, WorkflowValue } from "../api/workflow-defaults";
import { pieceName } from "../prompts/pieces";
import { PromptPieces } from "../prompts/prompt-pieces";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

type Source =
  | "literal"
  | "variable"
  | "parameter"
  | "secret"
  | "prompt"
  | "resource";

function sourceOf(value: WorkflowValue | FileValue): Source {
  if (typeof value === "string") return "literal";
  if (Array.isArray(value) || "prompt" in value) return "prompt";
  if ("resource" in value) return "resource";
  if ("parameter" in value) return "parameter";
  return "secret" in value ? "secret" : "variable";
}

// The text or the name a value holds; none for prompts.
function nameOf(value: WorkflowValue | FileValue): string {
  if (typeof value === "string") return value;
  if (Array.isArray(value) || "prompt" in value) return "";
  if ("resource" in value) return value.resource;
  if ("parameter" in value) return value.parameter;
  return "secret" in value ? value.secret : value.variable;
}

function valueOf(source: Source, name: string): FileValue {
  switch (source) {
    case "literal": return name;
    case "secret": return { secret: name };
    case "variable": return { variable: name };
    case "parameter": return { parameter: name };
    case "prompt": return { prompt: name };
    case "resource": return { resource: name };
  }
}

// Only file destinations accept prompts and resources.
export function Pairs<Value extends WorkflowValue | FileValue>({
  label,
  value,
  set,
  keyed,
  fileDestinations = false,
  prompts,
  origins,
}: {
  label: string;
  value: Pair<Value>[];
  set: (value: Pair<Value>[]) => void;
  keyed: string;
  fileDestinations?: boolean;
  // The prompts a file can take its text from, by name, and where each
  // comes from.
  prompts?: Record<string, string>;
  origins?: Record<string, Origin>;
}): ReactElement {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  // The file holding prompts whose pieces are shown.
  const [opened, setOpened] = useState<number>();
  return (
    <div className="grp">
      <span className="grp__k">{label}</span>
      {value.map((pair, at) => {
        const current: WorkflowValue | FileValue = pair.value;
        const source = sourceOf(current);
        const write = (patch: Partial<Pair<Value>>) =>
          set(
            value.map((one, index) =>
              index === at ? { ...one, ...patch } : one,
            ),
          );
        const field = {
          value: nameOf(current),
          "aria-label":
            source === "literal"
              ? text.valueLabel(label, at + 1)
              : text.configuredLabel(label, at + 1),
          placeholder:
            source === "literal" || source === "prompt"
              ? text.valuePlaceholder
              : text.configuredPlaceholder(source),
          spellCheck: false,
          onChange: (
            event: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement>,
          ) => write({ value: valueOf(source, event.target.value) as Value }),
        };
        return (
          <div
            className={
              source === "prompt"
                ? "workflow-value workflow-value--prompts"
                : "workflow-value"
            }
            key={at}
          >
            <input
              value={pair.key}
              aria-label={text.keyLabel(label, at + 1, keyed)}
              placeholder={keyed}
              spellCheck={false}
              onChange={(event) => write({ key: event.target.value })}
            />
            <select
              value={source}
              aria-label={text.sourceLabel(label, at + 1)}
              onChange={(event) => {
                const next = event.target.value as Source;
                if (next === "prompt") setOpened(at);
                const name =
                  next === "prompt"
                    ? (Object.keys(prompts ?? {}).sort()[0] ?? "")
                    : "";
                write({ value: valueOf(next, name) as Value });
              }}
            >
              <option value="literal">{text.literal}</option>
              <option value="variable">{text.variable}</option>
              <option value="parameter">{text.parameter}</option>
              <option value="secret">{text.secret}</option>
              {fileDestinations && (
                <>
                  <option value="prompt">{text.prompt}</option>
                  <option value="resource">{text.resource}</option>
                </>
              )}
            </select>
            {source === "prompt" ? (
              <div className="workflow-value__chain">
                {filePieces(current as FileValue).map((piece, index) => (
                  <Fragment key={index}>
                    {index > 0 && <span aria-hidden="true">+</span>}
                    <code>
                      {"text" in piece ? text.textChip : pieceName(piece)}
                    </code>
                  </Fragment>
                ))}
                <Button
                  variant="quiet"
                  aria-expanded={opened === at}
                  aria-label={text.piecesOf(label, at + 1, opened === at)}
                  onClick={() => setOpened(opened === at ? undefined : at)}
                >
                  {opened === at ? text.fold : readOnly ? text.see : text.edit}
                </Button>
              </div>
            ) : source === "literal" ? (
              <textarea {...field} rows={fileDestinations ? 4 : 1} />
            ) : (
              <input {...field} />
            )}
            {!readOnly && (
              <button
                type="button"
                onClick={() => set(value.filter((_, index) => index !== at))}
                aria-label={text.remove(label.toLowerCase(), at + 1)}
              >
                ×
              </button>
            )}
            {source === "prompt" && opened === at && (
              <div className="workflow-value__pieces">
                <p className="prompt-notice">{text.joined}</p>
                <PromptPieces
                  label={text.promptsLabel(label, at + 1)}
                  labelHidden
                  value={filePieces(current as FileValue)}
                  prompts={prompts ?? {}}
                  origins={origins}
                  set={(pieces) => write({ value: fileValue(pieces) as Value })}
                />
              </div>
            )}
          </div>
        );
      })}
      {readOnly && !value.length && <p className="sub">{text.none}</p>}
      {!readOnly && (
        <button
          className="add"
          type="button"
          onClick={() => set([...value, { key: "", value: "" as Value }])}
        >
          + {label.toLowerCase()}
        </button>
      )}
    </div>
  );
}

const messages = defineMessages({
  en: {
    secret: "Secret",
    variable: "Variable",
    parameter: "Parameter",
    literal: "Literal",
    prompt: "Prompts",
    resource: "Resource",
    promptsLabel: (label: string, n: number) => `${label} ${n} prompts`,
    piecesOf: (label: string, n: number, open: boolean) =>
      `${open ? "Fold" : "Show"} the prompts of ${label.toLowerCase()} ${n}`,
    textChip: "text",
    edit: "Edit",
    see: "Show",
    fold: "Close",
    joined:
      "The file holds these pieces end to end, separated by a blank line.",
    none: "None",
    keyLabel: (label: string, n: number, keyed: string) =>
      `${label} ${n} ${keyed}`,
    sourceLabel: (label: string, n: number) => `${label} ${n} Source`,
    valueLabel: (label: string, n: number) => `${label} ${n} Value`,
    configuredLabel: (label: string, n: number) =>
      `${label} ${n} Configured name`,
    valuePlaceholder: "Value",
    configuredPlaceholder: (
      source: "secret" | "variable" | "parameter" | "resource",
    ) =>
      ({
        resource: "Path, folder/ or / for all",
        secret: "Name of a secret",
        parameter: "Name of a project parameter",
        variable: "Name of a variable of the definitions",
      })[source],
    remove: (label: string, n: number) => `Remove ${label} ${n}`,
  },
  fr: {
    secret: "Secret",
    variable: "Variable",
    parameter: "Paramètre",
    literal: "Littéral",
    prompt: "Prompts",
    resource: "Ressource",
    promptsLabel: (label, n) => `${label} ${n} : prompts`,
    piecesOf: (label, n, open) =>
      `${open ? "Replier" : "Afficher"} les prompts de ${label.toLowerCase()} ${n}`,
    textChip: "texte",
    edit: "Modifier",
    see: "Voir",
    fold: "Fermer",
    joined:
      "Le fichier contient ces morceaux bout à bout, séparés par une ligne vide.",
    none: "Aucune",
    keyLabel: (label, n, keyed) => `${label} ${n} : ${keyed}`,
    sourceLabel: (label, n) => `${label} ${n} : source`,
    valueLabel: (label, n) => `${label} ${n} : valeur`,
    configuredLabel: (label, n) => `${label} ${n} : nom configuré`,
    valuePlaceholder: "Valeur",
    configuredPlaceholder: (source) =>
      ({
        resource: "Chemin, dossier/ ou / pour tout",
        secret: "Nom d'un secret",
        parameter: "Nom d'un paramètre du projet",
        variable: "Nom d'une variable des définitions",
      })[source],
    remove: (label, n) => `Retirer ${label} ${n}`,
  },
});
