import { useContext, useId, useState } from "react";
import type { KeyboardEvent } from "react";
import { Close } from "../../../design-system/src/components/icons";
import { ReadOnlyContext } from "../parts/read-only";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./runner-tags.css";

// A runner tag is a slug, as the server checks it.
const runnerTag = /^[a-z0-9-]{1,64}$/;

// The runner tags of a workflow, step or job, on one line: inherited, or a
// list of its own that replaces the inherited one, where an empty list
// clears it. Enter or a comma adds the tag typed; Backspace in an empty
// field removes the last one.
export function RunnerTags({
  value,
  inherited = [],
  change,
}: {
  value?: string[];
  inherited?: string[];
  change: (tags: string[] | undefined) => void;
}) {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  const id = useId();
  const [typed, setTyped] = useState("");
  const [problem, setProblem] = useState<string>();
  const custom = value !== undefined;
  const shown = value ?? inherited;

  function add(): void {
    const tag = typed.trim();
    if (!value || tag === "") return;
    if (!runnerTag.test(tag)) {
      setProblem(text.slug);
      return;
    }
    if (!value.includes(tag)) change([...value, tag]);
    setTyped("");
    setProblem(undefined);
  }
  function keyDown(event: KeyboardEvent<HTMLInputElement>): void {
    if (event.key === "Enter" || event.key === ",") {
      event.preventDefault();
      add();
    } else if (event.key === "Backspace" && typed === "" && value?.length) {
      change(value.slice(0, -1));
    }
  }

  return (
    <div className="ds-field runner-tags" role="group" aria-labelledby={id}>
      <span className="ds-field__label" id={id}>
        {text.runnerTags}
      </span>
      <div className="runner-tags__row">
        <select
          aria-label={text.modeLabel}
          value={custom ? "custom" : "inherit"}
          onChange={(event) => {
            setTyped("");
            setProblem(undefined);
            change(
              event.target.value === "inherit" ? undefined : [...inherited],
            );
          }}
        >
          <option value="inherit">{text.inherit}</option>
          <option value="custom">{text.custom}</option>
        </select>
        <div
          className={
            custom
              ? "runner-tags__box"
              : "runner-tags__box runner-tags__box--inherited"
          }
        >
          {shown.map((tag) => (
            <span key={tag} className="runner-tags__tag">
              {tag}
              {custom && !readOnly && (
                <button
                  type="button"
                  aria-label={text.remove(tag)}
                  onClick={() => change(value.filter((one) => one !== tag))}
                >
                  <Close size={12} />
                </button>
              )}
            </span>
          ))}
          {!custom && !inherited.length && (
            <span className="runner-tags__none">{text.noInherited}</span>
          )}
          {custom && !readOnly && (
            <input
              aria-label={text.add}
              aria-invalid={problem ? true : undefined}
              value={typed}
              placeholder={value.length ? "" : text.placeholder}
              spellCheck={false}
              onChange={(event) => {
                setTyped(event.target.value);
                setProblem(undefined);
              }}
              onKeyDown={keyDown}
              onBlur={add}
            />
          )}
        </div>
      </div>
      {problem ? (
        <span className="ds-field__error" role="alert">
          {problem}
        </span>
      ) : (
        custom &&
        !readOnly && <span className="ds-field__hint">{text.hint}</span>
      )}
    </div>
  );
}

const messages = defineMessages({
  en: {
    runnerTags: "Runner tags",
    modeLabel: "Runner tags mode",
    inherit: "Inherit",
    custom: "Custom",
    noInherited: "None inherited",
    add: "Add a runner tag",
    remove: (tag: string) => `Remove runner tag ${tag}`,
    placeholder: "No tag: the inherited ones are removed",
    hint: "Replaces the inherited tags. Enter adds the tag typed.",
    slug: "A tag has 1 to 64 lowercase letters, digits or hyphens.",
  },
  fr: {
    runnerTags: "Tags de runner",
    modeLabel: "Mode des tags de runner",
    inherit: "Hériter",
    custom: "Personnalisé",
    noInherited: "Aucun hérité",
    add: "Ajouter un tag de runner",
    remove: (tag) => `Retirer le tag de runner ${tag}`,
    placeholder: "Aucun tag : les tags hérités sont retirés",
    hint: "Remplace les tags hérités. Entrée ajoute le tag saisi.",
    slug: "Un tag compte de 1 à 64 minuscules, chiffres ou tirets.",
  },
});
