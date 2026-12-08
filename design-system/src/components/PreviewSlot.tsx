import { createContext } from "react";

/** AppShell owns the body geometry; Preview owns the panel content. */
export const PreviewSlotContext = createContext<{
  body: HTMLDivElement | null;
  mount: HTMLDivElement | null;
} | null>(null);
