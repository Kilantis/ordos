import { useEffect, useState } from "react";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { stateName } from "./pill";
import "./run-pipeline.css";

// One timer per mounted collection/detail, never one request per row.
export function useRunClock(active: boolean): void {
  const [, tick] = useState(0);
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => tick((value) => value + 1), 1000);
    return () => window.clearInterval(timer);
  }, [active]);
}

export function RunPipeline({
  steps,
  current,
  terminal = false,
}: {
  current?: string;
  terminal?: boolean;
  steps: { name: string; state: string; visits?: number }[];
}) {
  const text = useMessages(messages);
  if (steps.length === 0) return <span className="run-pipeline-empty">—</span>;
  return (
    <span
      className="run-pipeline"
      tabIndex={0}
      aria-label={
        current
          ? terminal
            ? text.lastStep(current)
            : text.currentStep(current)
          : text.noStep
      }
    >
      <span className="run-pipeline__hint" role="tooltip">
        {current
          ? terminal
            ? text.lastStep(current)
            : text.currentStep(current)
          : text.noStep}
      </span>
      {steps.map((step) => (
        <span
          key={step.name}
          className={`run-pipeline__dot run-pipeline__dot--${step.state.replaceAll(" ", "-")}`}
          title={`${text.stepState(step.name, stateName(step.state))}${step.visits ? ` · ${text.visits(step.visits)}` : ""}`}
          role="img"
          aria-label={`${text.stepState(step.name, stateName(step.state))}${step.visits ? `, ${text.visits(step.visits)}` : ""}`}
        />
      ))}
    </span>
  );
}

const messages = defineMessages({
  en: {
    lastStep: (step: string) => `Last step: ${step}`,
    currentStep: (step: string) => `Current step: ${step}`,
    noStep: "No step started",
    stepState: (step: string, state: string) => `${step}: ${state}`,
    visits: (count: number) => (count === 1 ? "1 visit" : `${count} visits`),
  },
  fr: {
    lastStep: (step) => `Dernière étape : ${step}`,
    currentStep: (step) => `Étape en cours : ${step}`,
    noStep: "Aucune étape démarrée",
    stepState: (step, state) => `${step} : ${state}`,
    visits: (count) => (count <= 1 ? `${count} passage` : `${count} passages`),
  },
});
