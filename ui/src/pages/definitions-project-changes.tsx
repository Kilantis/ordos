import type { ReactElement } from "react";
import type { Definitions } from "../api/api";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { sameDefinition } from "./definitions-draft";

// Shared by the comparison page and publication confirmation.
export function ProjectChanges({
  before,
  after,
}: {
  before?: Definitions;
  after: Definitions;
}): ReactElement {
  const text = useMessages(messages);
  return (
    <>
      <NamedChanges
        title={text.variables}
        labels={[
          text.variablesAdded,
          text.variablesChanged,
          text.variablesRemoved,
        ]}
        before={before?.variables ?? {}}
        after={after.variables ?? {}}
      />
      <NamedChanges
        title={text.experiments}
        labels={[
          text.variablesAdded,
          text.variablesChanged,
          text.variablesRemoved,
        ]}
        before={before?.experiments ?? {}}
        after={after.experiments ?? {}}
      />
      <NamedChanges
        title={text.prompts}
        labels={[
          text.promptsAdded,
          text.promptsChanged,
          text.promptsRemoved,
        ]}
        before={before?.prompts ?? {}}
        after={after.prompts ?? {}}
      />
      <NamedChanges
        title={text.elements}
        labels={[
          text.elementsAdded,
          text.elementsChanged,
          text.elementsRemoved,
        ]}
        before={before?.elements ?? {}}
        after={after.elements ?? {}}
      />
      {!sameDefinition(before?.context, after.context) && (
        <section className="dc-kind" aria-label={text.context}>
          <h3>{text.context}</h3>
          <p>{text.contextChanged}</p>
        </section>
      )}
    </>
  );
}

// The named project definitions added, changed and removed between
// two sets of definitions; nothing when they are the same.
function NamedChanges({
  title,
  labels,
  before,
  after,
}: {
  title: string;
  labels: readonly [string, string, string];
  before: Record<string, unknown>;
  after: Record<string, unknown>;
}): ReactElement | null {
  const added = Object.keys(after).filter(
    (name) => !Object.hasOwn(before, name),
  );
  const changed = Object.keys(after).filter(
    (name) =>
      Object.hasOwn(before, name) && !sameDefinition(before[name], after[name]),
  );
  const removed = Object.keys(before).filter(
    (name) => !Object.hasOwn(after, name),
  );
  if (added.length + changed.length + removed.length === 0) return null;
  return (
    <section className="dc-kind" aria-label={title}>
      <h3>{title}</h3>
      {(
        [
          [labels[0], added],
          [labels[1], changed],
          [labels[2], removed],
        ] as const
      ).map(
        ([label, names]) =>
          names.length > 0 && (
            <div key={label} className="dc-assets">
              <h4>{label}</h4>
              <ul>
                {names.sort().map((name) => (
                  <li key={name}>
                    <code>{name}</code>
                  </li>
                ))}
              </ul>
            </div>
          ),
      )}
    </section>
  );
}

const messages = defineMessages({
  en: {
    variables: "Variables",
    experiments: "Experiments",
    variablesAdded: "Added",
    variablesChanged: "Changed",
    variablesRemoved: "Removed",
    prompts: "Project prompts",
    promptsAdded: "Added",
    promptsChanged: "Changed",
    promptsRemoved: "Removed",
    elements: "Element declarations",
    elementsAdded: "Added",
    elementsChanged: "Changed",
    elementsRemoved: "Removed",
    context: "Project context",
    contextChanged: "The project context changed.",
  },
  fr: {
    variables: "Variables",
    experiments: "Expériences",
    variablesAdded: "Ajoutées",
    variablesChanged: "Modifiées",
    variablesRemoved: "Retirées",
    prompts: "Prompts du projet",
    promptsAdded: "Ajoutés",
    promptsChanged: "Modifiés",
    promptsRemoved: "Retirés",
    elements: "Déclarations des éléments",
    elementsAdded: "Ajoutées",
    elementsChanged: "Modifiées",
    elementsRemoved: "Retirées",
    context: "Contexte du projet",
    contextChanged: "Le contexte du projet a changé.",
  },
});
