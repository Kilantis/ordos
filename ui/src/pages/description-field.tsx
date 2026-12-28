import type { ReactElement } from "react";
import { TextArea } from "../parts/field";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

// The server refuses a longer description: it stays short enough to read in a
// list.
export const maxDescriptionChars = 200;

// What a workflow, a step or a job does. A draft can be saved without it, not
// published. Without `set`, the field only shows it.
export function DescriptionField({
  value = "",
  set,
}: {
  value?: string;
  set?: (value: string) => void;
}): ReactElement {
  const text = useMessages(messages);
  const length = [...value].length;
  return (
    <TextArea
      label={text.description}
      width="long"
      rows={2}
      value={value}
      set={(next) => set?.(next)}
      maxLength={maxDescriptionChars}
      required={set !== undefined}
      hint={
        set && (value.trim() ? `${length}/${maxDescriptionChars}` : text.hint)
      }
      error={set && length > maxDescriptionChars ? text.tooLong : undefined}
    />
  );
}

const messages = defineMessages({
  en: {
    description: "Description",
    hint: `What it does, in at most ${maxDescriptionChars} characters. Publication requires it.`,
    tooLong: `At most ${maxDescriptionChars} characters.`,
  },
  fr: {
    description: "Description",
    hint: `Ce qu'il fait, en ${maxDescriptionChars} caractères au plus. La publication l'exige.`,
    tooLong: `${maxDescriptionChars} caractères au plus.`,
  },
});
