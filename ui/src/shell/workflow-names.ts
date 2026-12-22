// Display names of the published workflows. Pages name a workflow by its
// current name, or by its ID when it has none.
import { useMemo } from "react";
import { listWorkflows } from "../api/api";
import { useAllowed } from "./permissions";
import { useApiQuery } from "./queries";

// Each published workflow's name, empty when it has none.
export type WorkflowNames = ReadonlyMap<string, string>;

export function useWorkflowNames(): WorkflowNames {
  const allowed = useAllowed()("list-definitions-workflows") === true;
  const answer = useApiQuery(
    ["published-workflows"],
    listWorkflows,
    () => false,
    !allowed,
  );
  return useMemo(() => {
    const names = new Map<string, string>();
    if (allowed && answer?.ok)
      for (const one of answer.value)
        names.set(one.id, one.workflow.name ?? "");
    return names;
  }, [allowed, answer]);
}

// The name of a workflow, or its ID.
export function workflowTitle(id: string, names: WorkflowNames): string {
  return names.get(id) || id;
}

// A workflow among choices: its name followed by its ID.
export function workflowChoice(id: string, names: WorkflowNames): string {
  const name = names.get(id);
  return name ? `${name} (${id})` : id;
}
