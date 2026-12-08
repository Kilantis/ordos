import type { ElementDeclaration } from "../api/contract";

type Declarations = Record<string, ElementDeclaration>;

// Definitions folders use ordered mappings; the API uses arrays with explicit keys.
export function elementDeclarationsValue(
  declarations: Declarations,
): object {
  return Object.fromEntries(
    Object.entries(declarations).map(([type, declaration]) => [
      type,
      {
        ...(declaration.counters?.length
          ? {
              counters: Object.fromEntries(
                declaration.counters.map(({ key, ...counter }) => [
                  key,
                  counter,
                ]),
              ),
            }
          : {}),
        ...(declaration.sections?.length
          ? {
              sections: Object.fromEntries(
                declaration.sections.map(({ key, ...section }) => [
                  key,
                  section,
                ]),
              ),
            }
          : {}),
        ...(declaration.entries?.length
          ? {
              entries: Object.fromEntries(
                declaration.entries.map(({ key, ...entry }) => [key, entry]),
              ),
            }
          : {}),
      },
    ]),
  );
}

function object(value: unknown, path: string): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw new Error(`${path}: expected an object`);
  return value as Record<string, unknown>;
}

export function readElementDeclarations(value: unknown): Declarations {
  return Object.fromEntries(
    Object.entries(object(value, "elements")).map(([type, value]) => {
      const path = `elements.${type}`;
      const declaration = object(value, path);
      const result: ElementDeclaration = {};
      for (const [kind, entries] of Object.entries(declaration)) {
        if (kind !== "counters" && kind !== "sections" && kind !== "entries")
          throw new Error(`${path}.${kind}: unknown field`);
        for (const [key, value] of Object.entries(
          object(entries, `${path}.${kind}`),
        )) {
          const fields = object(value, `${path}.${kind}.${key}`);
          const allowed = {
            counters: ["title", "mode", "unit"],
            sections: ["title"],
            entries: ["title", "section", "state", "who", "link", "detail"],
          }[kind];
          for (const [field, value] of Object.entries(fields)) {
            if (!allowed.includes(field) || typeof value !== "string")
              throw new Error(
                `${path}.${kind}.${key}.${field}: unexpected field or value`,
              );
          }
          if (typeof fields.title !== "string")
            throw new Error(`${path}.${kind}.${key}: expected a title`);
          if (kind === "counters") {
            if (fields.mode !== "sum" && fields.mode !== "last")
              throw new Error(
                `${path}.${kind}.${key}: expected mode sum or last`,
              );
            (result.counters ??= []).push({
              key,
              title: fields.title,
              mode: fields.mode,
              ...(fields.unit !== undefined
                ? { unit: fields.unit as string }
                : {}),
            });
          } else if (kind === "entries") {
            (result.entries ??= []).push({
              key,
              ...(fields as Record<string, string>),
              title: fields.title,
            });
          } else {
            (result.sections ??= []).push({ key, title: fields.title });
          }
        }
      }
      return [type, result];
    }),
  );
}
