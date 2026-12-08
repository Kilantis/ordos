import type { ReactElement } from "react";
import { FixedValue } from "../parts/definition-label";
import { Text, TextArea } from "../parts/field";
import { nameProblem } from "./definition-names";
import type { WorkflowDraft } from "./workflow-draft";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

// The server refuses a longer description: it stays short enough to read in
// the list of workflows.
export const maxDescriptionChars = 200;

// The general fields of a workflow, at the head of its diagram: its name,
// identifier and description. Without `edit`, the fields are disabled;
// `identity` says whether the ID can still change, and why the one typed
// cannot be used.
export function WorkflowInfo({
  draft,
  edit,
  identity,
}: {
  draft: WorkflowDraft;
  edit?: (what: Partial<WorkflowDraft>) => void;
  identity: { fixed: boolean; problem?: string };
}): ReactElement {
  const text = useMessages(messages);
  const description = draft.description ?? "";
  const length = [...description].length;
  return (
    <section className="wl-form-section wl-info" aria-label={text.general}>
      <fieldset className="wl-section-fields" disabled={!edit}>
        <div className="wl-form-fields">
          <Text
            label={text.name}
            width="medium"
            value={draft.name ?? ""}
            set={(name) => edit?.({ name })}
            error={edit && nameProblem(draft.name ?? "")}
          />
          {identity.fixed || !edit ? (
            <FixedValue label={text.identifier} value={draft.workflow} />
          ) : (
            <Text
              label={text.identifier}
              width="medium"
              value={draft.workflow}
              set={(workflow) => edit({ workflow })}
              hint={text.identifierHint}
              error={identity.problem}
              required
            />
          )}
        </div>
        <TextArea
          label={text.description}
          width="long"
          rows={2}
          value={description}
          set={(next) => edit?.({ description: next })}
          maxLength={maxDescriptionChars}
          hint={edit && `${length}/${maxDescriptionChars}`}
          error={
            edit && length > maxDescriptionChars
              ? text.descriptionTooLong
              : undefined
          }
        />
      </fieldset>
    </section>
  );
}

const messages = defineMessages({
  en: {
    general: "General",
    name: "Name",
    identifier: "Identifier",
    identifierHint: "Lowercase letters, digits and hyphens.",
    description: "Description",
    descriptionTooLong: `At most ${maxDescriptionChars} characters.`,
  },
  fr: {
    general: "Général",
    name: "Nom",
    identifier: "Identifiant",
    identifierHint: "Minuscules, chiffres et tirets.",
    description: "Description",
    descriptionTooLong: `${maxDescriptionChars} caractères au plus.`,
  },
});
