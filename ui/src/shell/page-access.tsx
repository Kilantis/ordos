import { useLocation, useMatches } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { Note } from "../parts/note";
import { pageAllowed, useAllowed } from "./permissions";

// Use the innermost route that declares an access rule.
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
