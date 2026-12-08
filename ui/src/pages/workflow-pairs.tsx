import { Fragment, useContext, useState } from "react";
import { Button } from "../../../design-system/src/components/Button";
import type { Origin } from "../prompts/origin";
import { ReadOnlyContext } from "../parts/read-only";
import type { ReactElement } from "react";
import type { Pair } from "./workflow-draft";
import { filePieces, fileValue } from "./workflow-draft";
import type { FileValue, WorkflowValue } from "../api/workflow-defaults";
import { PromptPieces } from "../prompts/prompt-pieces";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

// Destinations and their sources: literal text, a variable or a secret, and
// for files with prompts given, prompts in pieces.
export function Pairs<Value extends WorkflowValue | FileValue>({
  label,
  value,
  set,
  keyed,
  multiline = false,
  prompts,
  origins,
}: {
  label: string;
  value: Pair<Value>[];
  set: (value: Pair<Value>[]) => void;
  keyed: string;
  multiline?: boolean;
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
        const source =
          typeof current === "string"
            ? "literal"
            : Array.isArray(current) || "prompt" in current
              ? "prompt"
              : "secret" in current
                ? "secret"
                : "variable";
        const shown =
          typeof current === "string"
            ? current
            : Array.isArray(current) || "prompt" in current
              ? ""
              : "secret" in current
                ? current.secret
                : current.variable;
        const write = (patch: Partial<Pair<Value>>) =>
          set(
            value.map((one, index) =>
              index === at ? { ...one, ...patch } : one,
            ),
          );
        const field = {
          value: shown,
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
          ) => {
            const next = event.target.value;
            write({
              value: (source === "literal"
                ? next
                : source === "secret"
                  ? { secret: next }
                  : { variable: next }) as Value,
            });
          },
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
                if (event.target.value === "prompt") setOpened(at);
                write({
                  value: (event.target.value === "literal"
                    ? ""
                    : event.target.value === "secret"
                      ? { secret: "" }
                      : event.target.value === "prompt"
                        ? { prompt: Object.keys(prompts ?? {}).sort()[0] ?? "" }
                        : { variable: "" }) as Value,
                });
              }}
            >
              <option value="literal">{text.literal}</option>
              <option value="variable">{text.variable}</option>
              <option value="secret">{text.secret}</option>
              {(prompts || source === "prompt") && (
                <option value="prompt">{text.prompt}</option>
              )}
            </select>
            {source === "prompt" ? (
              <div className="workflow-value__chain">
                {filePieces(current as FileValue).map((piece, index) => (
                  <Fragment key={index}>
                    {index > 0 && <span aria-hidden="true">+</span>}
                    <code>
                      {"prompt" in piece ? piece.prompt : text.textChip}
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
              <textarea {...field} rows={multiline ? 4 : 1} />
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
    literal: "Literal",
    prompt: "Prompts",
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
    configuredPlaceholder: (source: "secret" | "variable") =>
      `Configured ${source} name`,
    remove: (label: string, n: number) => `Remove ${label} ${n}`,
  },
  fr: {
    secret: "Secret",
    variable: "Variable",
    literal: "Littéral",
    prompt: "Prompts",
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
      source === "secret"
        ? "Nom du secret configuré"
        : "Nom de la variable configurée",
    remove: (label, n) => `Retirer ${label} ${n}`,
  },
});
