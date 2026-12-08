import type { ReactElement, ReactNode, RefObject } from "react";
import { useBlocker } from "@tanstack/react-router";
import { FormPanel } from "../../../design-system/src/components/FormPanel";
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";
import "./drawer.css";

export function confirmDiscard(dirty: boolean): boolean {
  return !dirty || window.confirm(messages[currentLanguage()].discard);
}

export interface DrawerProps {
  frame: RefObject<HTMLDialogElement | null>;
  title: string;
  busy: boolean;
  dirty?: boolean;
  onClose: () => void;
  children: ReactNode;
}

export function Drawer({
  frame,
  title,
  busy,
  dirty = false,
  onClose,
  children,
}: DrawerProps): ReactElement {
  useBlocker({
    shouldBlockFn: () => busy || !confirmDiscard(dirty),
    enableBeforeUnload: dirty || busy,
  });
  return (
    <FormPanel
      open
      title={title}
      busy={busy}
      dirty={dirty}
      dialogRef={frame}
      beforeClose={() => !busy && confirmDiscard(dirty)}
      onClose={onClose}
    >
      {children}
    </FormPanel>
  );
}

const messages = defineMessages({
  en: {
    discard: "Discard the unsaved changes?",
  },
  fr: {
    discard: "Abandonner les modifications non enregistrées ?",
  },
});
