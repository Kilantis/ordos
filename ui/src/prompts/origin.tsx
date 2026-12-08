import type { ReactElement } from "react";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

// Where a prompt or a piece of context comes from, from the most general.
export type Origin = "project" | "workflow" | "step" | "job" | "agent";

export function OriginTag({
  origin,
  name,
}: {
  origin: Origin;
  // The step or job named, for those origins.
  name?: string;
}): ReactElement {
  const text = useMessages(messages);
  return (
    <span className={`origin-tag origin-tag--${origin}`}>
      {text[origin](name)}
    </span>
  );
}

const messages = defineMessages({
  en: {
    project: (_?: string) => "Project",
    workflow: (_?: string) => "Workflow",
    step: (name?: string) => (name ? `Step ${name}` : "Step"),
    job: (name?: string) => (name ? `Job ${name}` : "Job"),
    agent: (_?: string) => "This agent",
  },
  fr: {
    project: () => "Projet",
    workflow: () => "Workflow",
    step: (name) => (name ? `Étape ${name}` : "Étape"),
    job: (name) => (name ? `Job ${name}` : "Job"),
    agent: () => "Cet agent",
  },
});
