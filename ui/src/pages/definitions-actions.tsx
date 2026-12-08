import { createContext, useContext, useEffect, useRef, useState } from "react";
import type { ReactElement, ReactNode } from "react";
import { useBlocker } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { Dialog } from "../../../design-system/src/components/Dialog";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { LocalPageActions } from "../shell/actions";

// Actions exposed by the active editor to the definitions toolbar.
export interface EditorActions {
  // Edits are not in the draft yet.
  dirty: boolean;
  saving: boolean;
  // Why the edits cannot be saved yet, such as YAML to correct.
  blocked?: string;
  // Short status shown in the toolbar.
  state?: string;
  save: () => void;
  cancel: () => void;
  // The editor shows its YAML in place of its form; absent when it has none.
  yaml?: { shown: boolean; available: boolean; show: (shown: boolean) => void };
  // Whether the selected definitions can be edited.
  editable: boolean;
}

interface Scope {
  editor?: EditorActions;
  set: (editor: EditorActions | undefined) => void;
  // What the last section action did, such as a publication; it stays while
  // the page reads the definitions again.
  notice: string;
  setNotice: (notice: string) => void;
}

const ScopeContext = createContext<Scope | undefined>(undefined);

// Share editor actions and notices across the definitions toolbars.
export function DefinitionsEditorScope({ children }: { children: ReactNode }) {
  const [editor, set] = useState<EditorActions>();
  const [notice, setNotice] = useState("");
  return (
    <ScopeContext.Provider value={{ editor, set, notice, setNotice }}>
      <LocalPageActions>{children}</LocalPageActions>
    </ScopeContext.Provider>
  );
}

// The notice of the last section action, kept by the definitions pages and
// held locally elsewhere.
export function useSectionNotice(): [string, (notice: string) => void] {
  const scope = useContext(ScopeContext);
  const local = useState("");
  return scope ? [scope.notice, scope.setNotice] : local;
}

// The editor registered on the page, if any.
export function useRegisteredEditor(): EditorActions | undefined {
  return useContext(ScopeContext)?.editor;
}

// Register the edits of an editor while it is shown. Returns false outside a
// definitions page, where the editor offers its own buttons.
export function useEditorActions(actions: EditorActions | undefined): boolean {
  const scope = useContext(ScopeContext);
  const latest = useRef(actions);
  latest.current = actions;
  const set = scope?.set;
  const registered = actions !== undefined;
  const { dirty, saving, blocked, state, editable } = actions ?? {
    dirty: false,
    saving: false,
    editable: false,
  };
  const hasYaml = actions?.yaml !== undefined;
  const yamlShown = actions?.yaml?.shown ?? false;
  const yamlAvailable = actions?.yaml?.available ?? false;
  useEffect(() => {
    if (!set) return;
    set(
      registered
        ? {
            dirty,
            saving,
            blocked,
            state,
            editable,
            save: () => latest.current?.save(),
            cancel: () => latest.current?.cancel(),
            yaml: hasYaml
              ? {
                  shown: yamlShown,
                  available: yamlAvailable,
                  show: (shown: boolean) => latest.current?.yaml?.show(shown),
                }
              : undefined,
          }
        : undefined,
    );
  }, [
    set,
    registered,
    dirty,
    saving,
    blocked,
    state,
    editable,
    hasYaml,
    yamlShown,
    yamlAvailable,
  ]);
  useEffect(() => () => set?.(undefined), [set]);
  return scope !== undefined;
}

// Leaving a page with unsaved edits asks what to do with them: save them,
// discard them, or stay. `save` resolves true once they are saved.
export function useLeaveGuard(
  dirty: boolean,
  save: () => Promise<boolean>,
  discard?: () => void,
): ReactElement {
  const text = useMessages(messages);
  const [busy, setBusy] = useState(false);
  const blocker = useBlocker({
    shouldBlockFn: () => dirty,
    withResolver: true,
    enableBeforeUnload: dirty,
  });
  if (blocker.status !== "blocked") return <></>;
  return (
    <Dialog
      open
      title={text.title}
      description={text.description}
      onClose={() => blocker.reset?.()}
      beforeClose={() => !busy}
      footer={
        <>
          <Button disabled={busy} onClick={() => blocker.reset?.()}>
            {text.stay}
          </Button>
          <Button
            disabled={busy}
            onClick={() => {
              discard?.();
              blocker.proceed?.();
            }}
          >
            {text.discard}
          </Button>
          <Button
            variant="primary"
            disabled={busy}
            onClick={() => {
              setBusy(true);
              void save()
                .then((saved) =>
                  saved ? blocker.proceed?.() : blocker.reset?.(),
                )
                .finally(() => setBusy(false));
            }}
          >
            {busy ? text.saving : text.save}
          </Button>
        </>
      }
    >
      {null}
    </Dialog>
  );
}

const messages = defineMessages({
  en: {
    title: "Unsaved changes",
    description:
      "The changes on this page are not saved in the draft. Save them, discard them, or stay on the page.",
    stay: "Stay here",
    discard: "Discard",
    save: "Save",
    saving: "Saving…",
  },
  fr: {
    title: "Modifications non enregistrées",
    description:
      "Les modifications de cette page ne sont pas enregistrées dans le brouillon. Enregistrez-les, abandonnez-les ou restez sur la page.",
    stay: "Rester ici",
    discard: "Abandonner",
    save: "Enregistrer",
    saving: "Enregistrement…",
  },
});
