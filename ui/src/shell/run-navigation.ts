import { useLocation } from "@tanstack/react-router";
import { useMemo } from "react";
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

const messages = defineMessages({
  en: {
    overview: "Overview",
    runs: "Runs",
    trials: "Trials",
    elements: "Elements",
  },
  fr: {
    overview: "Synthèse",
    runs: "Runs",
    trials: "Essais",
    elements: "Éléments",
  },
});

const origins: Record<string, keyof (typeof messages)["en"]> = {
  "/": "overview",
  "/runs": "runs",
  "/trials": "trials",
  "/elements": "elements",
};

export function validRunOrigin(value: unknown): string | undefined {
  if (
    typeof value !== "string" ||
    !value.startsWith("/") ||
    value.startsWith("//")
  )
    return;
  try {
    const url = new URL(value, "https://ordos.invalid");
    if (url.origin === "https://ordos.invalid" && origins[url.pathname])
      return url.pathname + url.search;
  } catch {
    /* Invalid origins fall back to Runs. */
  }
}

export function runParent(search: Record<string, unknown>) {
  const from = validRunOrigin(search.from);
  if (from) {
    const url = new URL(from, "https://ordos.invalid");
    return {
      to: url.pathname,
      label: messages[currentLanguage()][origins[url.pathname]],
      search: Object.fromEntries(url.searchParams),
    };
  }
  const filters: Record<string, string> = {};
  for (const key of [
    "state",
    "workflow",
    "elementType",
    "elementId",
    "q",
    "sort",
    "order",
  ]) {
    if (typeof search[key] === "string") filters[key] = search[key];
  }
  return {
    to: "/runs",
    label: messages[currentLanguage()].runs,
    search: filters,
  };
}

// Keep the collection context through runs and attempts, including a reload.
export function useRunNavigationSearch() {
  const location = useLocation();
  return useMemo(() => {
    if (!location.pathname.startsWith("/runs"))
      return { from: validRunOrigin(location.href) };
    return {
      state: location.search.state,
      workflow: location.search.workflow,
      elementType: location.search.elementType,
      elementId: location.search.elementId,
      q: location.search.q,
      sort:
        location.search.sort === "created" ||
        location.search.sort === "workflow" ||
        location.search.sort === "element" ||
        location.search.sort === "state"
          ? location.search.sort
          : undefined,
      order: location.search.order,
      resources: location.search.resources,
      tab:
        location.search.tab === "jobs" || location.search.tab === "resources"
          ? location.search.tab
          : undefined,
      from: location.pathname.startsWith("/runs/")
        ? validRunOrigin(location.search.from)
        : validRunOrigin(location.href),
    };
  }, [location.href, location.pathname, location.search]);
}
