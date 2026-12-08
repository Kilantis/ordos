import { useEffect } from "react";
import { useMatches } from "@tanstack/react-router";
import { useLanguage } from "../../../design-system/src/i18n";

export interface RouteHeading {
  heading: (params: Record<string, string>) => string;
}

// Use the innermost route that supplies a heading.
export function useHeading(): string {
  useLanguage();
  const matches = useMatches();
  for (let at = matches.length - 1; at >= 0; at -= 1) {
    const metadata = matches[at].staticData as Partial<RouteHeading>;
    if (metadata.heading !== undefined) {
      return metadata.heading(matches[at].params as Record<string, string>);
    }
  }
  return "ordos";
}

export function useTitle(title: string | undefined): void {
  const language = useLanguage();
  useEffect(() => {
    if (title === undefined || title === "") {
      return;
    }
    document.title = `ordos — ${title}`;
  }, [title, language]);
}

declare module "@tanstack/react-router" {
  interface StaticDataRouteOption extends Partial<RouteHeading> {}
}
