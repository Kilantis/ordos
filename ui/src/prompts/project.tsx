import { createContext, useContext } from "react";
import type { PromptPiece } from "./pieces";
import type { Origin } from "./origin";
import type { Variables } from "../pages/definitions-variable-set";

// The prompts, the context and the variables of the definitions shown, which
// every workflow reads.
export interface ProjectPrompts {
  prompts: Record<string, string>;
  context: PromptPiece[];
  variables: Variables;
}

export const ProjectPromptsContext = createContext<ProjectPrompts>({
  prompts: {},
  context: [],
  variables: {},
});

// The prompts a workflow reads: the project's, replaced by its own of the
// same name.
export function useWorkflowPrompts(
  own: Record<string, string> | undefined,
): Record<string, string> {
  const project = useContext(ProjectPromptsContext);
  return { ...project.prompts, ...own };
}

export function useProjectContext(): PromptPiece[] {
  return useContext(ProjectPromptsContext).context;
}

// The variables that can choose a prompt by its name.
export function usePromptVariables(): Variables {
  return useContext(ProjectPromptsContext).variables;
}

// Where each prompt a workflow reads comes from.
export function usePromptOrigins(
  own: Record<string, string> | undefined,
): Record<string, Origin> {
  const project = useContext(ProjectPromptsContext);
  return {
    ...Object.fromEntries(
      Object.keys(project.prompts).map((name) => [
        name,
        "project" as const,
      ]),
    ),
    ...Object.fromEntries(
      Object.keys(own ?? {}).map((name) => [name, "workflow" as const]),
    ),
  };
}
