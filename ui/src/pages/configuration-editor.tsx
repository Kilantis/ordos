import { useState } from "react";
import type { ReactElement } from "react";
import { useBlocker } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { Dialog } from "../../../design-system/src/components/Dialog";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

export interface ConfigurationEditState {
  dirty: boolean;
  busy: boolean;
}

// Render `guard` to confirm discarding edits before switching modes or leaving
// the page. Both actions are blocked while changes are being applied.
export function useConfigurationEditor(): {
  yaml: boolean;
  showYaml: (yaml: boolean) => void;
  editStateChanged: (state: ConfigurationEditState) => void;
  guard: ReactElement | null;
} {
  const text = useMessages(messages);
  const [yaml, setYaml] = useState(false);
  const [editState, editStateChanged] = useState<ConfigurationEditState>({
    dirty: false,
    busy: false,
  });
  // The mode asked for while edits wait for a decision.
  const [pending, setPending] = useState<boolean>();
  const guarded = editState.dirty || editState.busy;
  const blocker = useBlocker({
    shouldBlockFn: () => guarded,
    withResolver: true,
    enableBeforeUnload: guarded,
  });

  function showYaml(next: boolean): void {
    if (next === yaml) return;
    if (guarded) setPending(next);
    else setYaml(next);
  }
  function stay(): void {
    setPending(undefined);
    blocker.reset?.();
  }
  function discard(): void {
    editStateChanged({ dirty: false, busy: false });
    if (pending !== undefined) setYaml(pending);
    setPending(undefined);
    blocker.proceed?.();
  }

  const asking = blocker.status === "blocked" || pending !== undefined;
  const guard = asking ? (
    <Dialog
      open
      title={editState.busy ? text.applyingTitle : text.title}
      description={editState.busy ? text.applying : text.description}
      onClose={stay}
      footer={
        <>
          <Button onClick={stay}>{text.stay}</Button>
          {!editState.busy && (
            <Button variant="primary" onClick={discard}>
              {text.discard}
            </Button>
          )}
        </>
      }
    >
      {null}
    </Dialog>
  ) : null;
  return { yaml, showYaml, editStateChanged, guard };
}

const messages = defineMessages({
  en: {
    title: "Unsaved changes",
    description:
      "Your changes on this page are not applied. Stay to review and apply them, or discard them.",
    applyingTitle: "Changes being applied",
    applying: "Wait until the changes are applied before leaving this page.",
    stay: "Stay here",
    discard: "Discard",
  },
  fr: {
    title: "Modifications non enregistrées",
    description:
      "Vos modifications sur cette page ne sont pas appliquées. Restez pour les vérifier et les appliquer, ou abandonnez-les.",
    applyingTitle: "Application en cours",
    applying:
      "Attendez la fin de l'application des changements avant de quitter cette page.",
    stay: "Rester ici",
    discard: "Abandonner",
  },
});
