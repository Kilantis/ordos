import { useSyncExternalStore, type ReactNode } from "react";

export type Language = "en" | "fr";

type Texts<T> = {
  [K in keyof T]: string | ((...args: never[]) => ReactNode);
};

/** Texts of one component in every language. */
export type Messages<T extends Texts<T>> = Record<Language, T>;

let current: Language = "en";
let storageKey: string | undefined;
const listeners = new Set<() => void>();

/** Checks that the French texts have the same keys and signatures as the English ones. */
export function defineMessages<T extends Texts<T>>(messages: {
  en: T;
  fr: NoInfer<T>;
}): Messages<T> {
  return messages;
}

/**
 * Restores the saved language, or uses French when the browser prefers it.
 * Applications that never call it stay in English.
 */
export function startLanguage(key: string): void {
  storageKey = key;
  let saved: string | null = null;
  try {
    saved = window.localStorage.getItem(key);
  } catch {
    /* Storage may be disabled. */
  }
  if (saved === "en" || saved === "fr") {
    apply(saved);
  } else {
    apply(navigator.language.toLowerCase().startsWith("fr") ? "fr" : "en");
  }
}

export function setLanguage(language: Language): void {
  apply(language);
  if (storageKey === undefined) return;
  try {
    window.localStorage.setItem(storageKey, language);
  } catch {
    /* Keep the choice for this page. */
  }
}

export function currentLanguage(): Language {
  return current;
}

/** Locale for Intl formatting, keeping the browser's region when it uses the same language. */
export function currentLocale(): string {
  return (
    navigator.languages.find(
      (tag) => tag.toLowerCase().split("-")[0] === current,
    ) ?? current
  );
}

export function useLanguage(): Language {
  return useSyncExternalStore(subscribe, currentLanguage);
}

export function useMessages<T extends Texts<T>>(messages: Messages<T>): T {
  return messages[useLanguage()];
}

function apply(language: Language): void {
  document.documentElement.lang = language;
  if (language === current) return;
  current = language;
  for (const listener of listeners) listener();
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}
