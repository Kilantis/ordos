import { useLocation, useMatches } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { Note } from "../parts/note";
import { pageAllowed, useAllowed } from "./permissions";

/**
 * The page, or a refusal when the caller may not open it. The innermost route
 * that declares an access decides.
 */
export function PageAccess({ children }: { children: ReactNode }): ReactNode {
  const text = useMessages(messages);
  const can = useAllowed();
  const canOnTrial = useAllowed(true);
  const { search } = useLocation();
  const matches = useMatches();
  const declared = [...matches]
    .reverse()
    .find((match) => match.staticData.access !== undefined)?.staticData.access;
  const allowed = pageAllowed(can, declared, search, canOnTrial);
  if (allowed === undefined) return null;
  return allowed ? children : <Note error>{text.denied}</Note>;
}

const messages = defineMessages({
  en: { denied: "You do not have permission to view this page." },
  fr: { denied: "Vous n’avez pas la permission de consulter cette page." },
});
