// Who else works on a draft: each tab signals the draft and what it shows
// every 30 seconds, and reads the other tabs at the same pace.
import { useEffect } from "react";
import { useQuery } from "@tanstack/react-query";
import { draftPresence, signalDraftPresence } from "../api/api";
import { useIdentityId, usePermissions } from "../shell/permissions";
import {
  currentLanguage,
  currentLocale,
  defineMessages,
} from "../../../design-system/src/i18n";

export const presenceIntervalMs = 30_000;
// A tab hidden longer than this stops signalling until it is shown again.
export const presenceHiddenMs = 2 * 60_000;

const tabKey = "ordos-definitions-tab";
let unstoredTab: string | undefined;

// One identifier per tab, kept while the tab lives.
export function tabId(): string {
  try {
    const kept = sessionStorage.getItem(tabKey);
    if (kept && /^[A-Za-z0-9_-]{1,64}$/.test(kept)) return kept;
    const made = crypto.randomUUID();
    sessionStorage.setItem(tabKey, made);
    return made;
  } catch {
    unstoredTab ??= crypto.randomUUID();
    return unstoredTab;
  }
}

// What a tab shows: the workflow list, a workflow or the Triggers page.
export const openWorkflows = "workflows";
export const openTriggers = "triggers";
export const openWorkflow = (id: string) => `workflow:${id}`;

// Another identity working on the draft, with what its tabs show.
export interface Colleague {
  identity: string;
  open: string[];
}

// Signal `open` in `draft` while both are defined, and list the other
// identities working on that draft. The caller's own tabs are left out.
export function useDraftPresence(
  open: string | undefined,
  draft: string | undefined,
): Colleague[] {
  const can = usePermissions();
  const me = useIdentityId();
  const shown = draft !== undefined ? open : undefined;
  const signalling =
    shown !== undefined && can("definitions.drafts.presence.update") === true;
  const listing =
    shown !== undefined && can("definitions.drafts.presence.list") === true;

  useEffect(() => {
    if (!signalling || shown === undefined || draft === undefined) return;
    const tab = tabId();
    let hiddenSince =
      document.visibilityState === "hidden" ? Date.now() : undefined;
    const signal = () => {
      if (
        hiddenSince !== undefined &&
        Date.now() - hiddenSince > presenceHiddenMs
      )
        return;
      void signalDraftPresence(draft, tab, shown);
    };
    const visibility = () => {
      if (document.visibilityState === "hidden") hiddenSince ??= Date.now();
      else {
        const resumed = hiddenSince !== undefined;
        hiddenSince = undefined;
        if (resumed) signal();
      }
    };
    signal();
    const timer = window.setInterval(signal, presenceIntervalMs);
    document.addEventListener("visibilitychange", visibility);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", visibility);
    };
  }, [signalling, shown, draft]);

  const answer = useQuery({
    queryKey: ["draft-presence", draft],
    queryFn: () => draftPresence(draft!),
    enabled: listing,
    refetchInterval: presenceIntervalMs,
    refetchOnWindowFocus: true,
  });
  if (!listing || !answer.data?.ok || me === undefined || draft === undefined)
    return [];
  return answer.data.value.items
    .filter((item) => item.identity !== me)
    .map((item) => ({
      identity: item.identity,
      open: [
        ...new Set(item.tabs.flatMap((tab) => (tab.open ? [tab.open] : []))),
      ],
    }))
    .filter((colleague) => colleague.open.length > 0);
}

// The identities that have `open` shown.
export function showing(colleagues: Colleague[], open: string): string[] {
  return colleagues
    .filter((colleague) => colleague.open.includes(open))
    .map((colleague) => colleague.identity);
}

function people(identities: string[]): string {
  return new Intl.ListFormat(currentLocale(), { type: "conjunction" }).format(
    identities,
  );
}

// "Paul is also editing this workflow."
export function alsoEditingWorkflow(identities: string[]): string {
  return messages[currentLanguage()].workflow(
    people(identities),
    identities.length,
  );
}

export function alsoEditingTriggers(identities: string[]): string {
  return messages[currentLanguage()].triggers(
    people(identities),
    identities.length,
  );
}

// "Paul (review, Triggers)": who works on the draft and what they show.
export function colleagueText(colleague: Colleague): string {
  const text = messages[currentLanguage()];
  const shown = colleague.open.map((open) =>
    open === openTriggers
      ? text.triggerPage
      : open === openWorkflows
        ? text.workflowList
        : open.startsWith("workflow:")
          ? open.slice("workflow:".length)
          : open,
  );
  return shown.length === 0
    ? colleague.identity
    : `${colleague.identity} (${shown.join(", ")})`;
}

const messages = defineMessages({
  en: {
    workflow: (who: string, count: number) =>
      `${who} ${count === 1 ? "is" : "are"} also editing this workflow`,
    triggers: (who: string, count: number) =>
      `${who} ${count === 1 ? "is" : "are"} also editing the triggers`,
    triggerPage: "Triggers",
    workflowList: "workflow list",
  },
  fr: {
    workflow: (who, count) =>
      `${who} ${count === 1 ? "modifie" : "modifient"} aussi ce workflow`,
    triggers: (who, count) =>
      `${who} ${count === 1 ? "modifie" : "modifient"} aussi les déclencheurs`,
    triggerPage: "Déclencheurs",
    workflowList: "liste des workflows",
  },
});
