import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";
import type { Assignment, Condition } from "./contract";

// What a role is limited to, or nothing when it applies everywhere.
export function conditionLabel(condition: Condition | undefined): string {
  const text = messages[currentLanguage()];
  return [
    condition?.prefix ? text.underPrefix(condition.prefix) : "",
    condition?.elementType ? text.onElements(condition.elementType) : "",
  ]
    .filter((part) => part !== "")
    .join(text.and);
}

export function assignmentLabel({ role, condition }: Assignment): string {
  const limit = conditionLabel(condition);
  return limit === "" ? role : `${role} (${limit})`;
}

// Compare assignments by their fields. Translated labels can coincide.
export function assignmentKey({ role, condition }: Assignment): string {
  return JSON.stringify([role, condition?.prefix ?? "", condition?.elementType ?? ""]);
}

// An assignment as the server stores it, with empty limits omitted.
export function declaredAssignment({ role, condition }: Assignment): Assignment {
  const limits: Condition = {};
  if (condition?.prefix) limits.prefix = condition.prefix;
  if (condition?.elementType) limits.elementType = condition.elementType;
  return Object.keys(limits).length ? { role, condition: limits } : { role };
}

// The server stores each distinct assignment once.
export function normalizeAssignments(roles: Assignment[]): Assignment[] {
  const unique = new Map<string, Assignment>();
  for (const one of roles.map(declaredAssignment))
    unique.set(assignmentKey(one), one);
  return [...unique.values()];
}

const messages = defineMessages({
  en: {
    underPrefix: (prefix: string) => `keys starting with ${prefix}`,
    onElements: (type: string) => `elements of type ${type}`,
    and: " and ",
  },
  fr: {
    underPrefix: (prefix) => `clés commençant par ${prefix}`,
    onElements: (type) => `éléments de type ${type}`,
    and: " et ",
  },
});
