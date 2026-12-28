import type { ReactElement } from "react";
import { FixedValue } from "../parts/definition-label";
import { Text } from "../parts/field";
import { nameProblem } from "./definition-names";
import { DescriptionField } from "./description-field";
import type { WorkflowDraft } from "./workflow-draft";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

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
        <DescriptionField
          value={draft.description}
          set={edit && ((description) => edit({ description }))}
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
    identifierHint:
      "Lowercase letters, digits and hyphens, in parts separated by /, such as team/review.",
  },
  fr: {
    general: "Général",
    name: "Nom",
    identifier: "Identifiant",
    identifierHint:
      "Minuscules, chiffres et tirets, en parties séparées par /, comme equipe/revue.",
  },
});
