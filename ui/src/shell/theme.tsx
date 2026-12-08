import { ThemeToggle } from "../../../design-system/src/components/ThemeToggle";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { useState } from "react";
import type { ReactElement } from "react";

export type Theme = "light" | "dark";

const themeStorageKey = "ordos-theme";

const darkModeQuery = "(prefers-color-scheme: dark)";

export function readTheme(): Theme {
  let savedTheme: string | null = null;
  try {
    savedTheme = window.localStorage.getItem(themeStorageKey);
  } catch {
    /* Storage may be disabled. */
  }
  if (savedTheme === "light" || savedTheme === "dark") {
    return savedTheme;
  }
  return window.matchMedia(darkModeQuery).matches ? "dark" : "light";
}

export function applyTheme(theme: Theme): void {
  document.documentElement.dataset.theme = theme;
}

export function saveTheme(theme: Theme): void {
  applyTheme(theme);
  try {
    window.localStorage.setItem(themeStorageKey, theme);
  } catch {
    /* Keep the choice for this page. */
  }
}

export function ThemeSwitch(): ReactElement {
  const [theme, setTheme] = useState<Theme>(readTheme);
  const text = useMessages(messages);
  return (
    <ThemeToggle
      theme={theme}
      labels={text}
      onThemeChange={(next) => {
        saveTheme(next);
        setTheme(next);
      }}
    />
  );
}

const messages = defineMessages({
  en: {
    light: "Switch to light mode",
    dark: "Switch to dark mode",
  },
  fr: {
    light: "Passer en mode clair",
    dark: "Passer en mode sombre",
  },
});
