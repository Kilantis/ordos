// Identifiers and display names of workflow and trigger definitions, checked
// with the server's rules.
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

export const maxNameLength = 100;

// An identifier the published definitions do not contain yet must be a
// lowercase letter followed by lowercase letters, digits and hyphens.
// Published identifiers keep the syntax they were published with.
export function isNewId(id: string): boolean {
  return /^[a-z][a-z0-9-]*$/.test(id);
}

// Why `id` cannot identify a new definition; `taken` says whether another
// definition of the draft uses it.
export function idProblem(id: string, taken: boolean): string | undefined {
  const text = messages[currentLanguage()];
  if (id === "") return text.idRequired;
  if (!isNewId(id)) return text.idFormat;
  if (taken) return text.idTaken;
  return undefined;
}

export function idFixedText(): string {
  return messages[currentLanguage()].idFixed;
}

// Why publication would refuse `name`. Surrounding spaces do not count: the
// name is saved without them.
export function nameProblem(name: string): string | undefined {
  const text = messages[currentLanguage()];
  // Go's unicode.IsControl: C0 controls, DEL and C1 controls.
  if (/[\u0000-\u001f\u007f-\u009f]/.test(name)) return text.nameControl;
  const length = [...name.trim()].length;
  if (length > maxNameLength) return text.nameTooLong(length);
  return undefined;
}

// The name as saved: without surrounding spaces, absent when empty.
export function savedName(name: string | undefined): string | undefined {
  const trimmed = name?.trim();
  return trimmed ? trimmed : undefined;
}

// A free identifier for a copy of `id`, such as review-copy or review-copy-2.
export function copyId(id: string, taken: (id: string) => boolean): string {
  let base = id.toLowerCase().replace(/[^a-z0-9-]+/g, "-");
  if (!/^[a-z]/.test(base)) base = `w-${base}`;
  base = `${base.replace(/-+$/, "")}-${messages[currentLanguage()].copySuffix}`;
  let candidate = base;
  for (let n = 2; taken(candidate); n++) candidate = `${base}-${n}`;
  return candidate;
}

// The name of a copy of the definition `id` named `name`.
export function copyName(id: string, name: string | undefined): string {
  return messages[currentLanguage()].copyName(savedName(name) ?? id);
}

const messages = defineMessages({
  en: {
    idRequired: "Enter an identifier.",
    idFormat:
      "Use lowercase letters, digits and hyphens, starting with a letter.",
    idTaken: "This identifier is already used in the draft.",
    idFixed: "The identifier of a published definition cannot change.",
    nameControl:
      "The name cannot contain line breaks, tabs or other control characters.",
    nameTooLong: (length: number) =>
      `The name is too long: ${length} characters, at most ${maxNameLength}.`,
    copySuffix: "copy",
    copyName: (name: string) => `${name} (copy)`,
  },
  fr: {
    idRequired: "Saisissez un identifiant.",
    idFormat:
      "Utilisez des lettres minuscules, des chiffres et des tirets, en commençant par une lettre.",
    idTaken: "Cet identifiant est déjà utilisé dans le brouillon.",
    idFixed: "L'identifiant d'une définition publiée ne peut pas changer.",
    nameControl:
      "Le nom ne peut pas contenir de retour à la ligne, de tabulation ni d'autre caractère de contrôle.",
    nameTooLong: (length) =>
      `Le nom est trop long : ${length} caractères, ${maxNameLength} au maximum.`,
    copySuffix: "copie",
    copyName: (name) => `${name} (copie)`,
  },
});
