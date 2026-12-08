import { useEffect, useState, type ReactElement } from "react";
import { defineMessages, useMessages } from "../i18n";
import { IconButton } from "./IconButton";
import { Moon, Sun } from "./icons";

export type Theme = "light" | "dark";

export interface ThemeToggleProps {
  /** Control the theme from the application when it stores the preference. */
  theme?: Theme;
  onThemeChange?: (theme: Theme) => void;
  /** Key used when the component stores the preference itself. */
  storageKey?: string;
  labels?: { light?: string; dark?: string };
}

function preferred(storageKey: string): Theme {
  try {
    const stored = localStorage.getItem(storageKey);
    if (stored === "dark" || stored === "light") return stored;
  } catch {
    // Browser privacy settings may block preference storage.
  }
  return window.matchMedia("(prefers-color-scheme: dark)").matches
    ? "dark"
    : "light";
}

export function ThemeToggle({
  theme,
  onThemeChange,
  storageKey = "sienna-theme",
  labels,
}: ThemeToggleProps): ReactElement {
  const text = useMessages(messages);
  const [internal, setInternal] = useState<Theme>("light");
  const current = theme ?? internal;

  useEffect(() => {
    if (theme === undefined) setInternal(preferred(storageKey));
  }, [storageKey, theme]);

  useEffect(() => {
    document.documentElement.dataset.theme = current;
  }, [current]);

  const next: Theme = current === "light" ? "dark" : "light";
  const label =
    next === "dark"
      ? (labels?.dark ?? text.dark)
      : (labels?.light ?? text.light);

  return (
    <IconButton
      label={label}
      onClick={() => {
        if (theme === undefined) {
          setInternal(next);
          try {
            localStorage.setItem(storageKey, next);
          } catch {
            // Keep the selected theme for this session when storage is blocked.
          }
        }
        onThemeChange?.(next);
      }}
    >
      {current === "light" ? <Moon /> : <Sun />}
    </IconButton>
  );
}

const messages = defineMessages({
  en: {
    dark: "Switch to dark mode",
    light: "Switch to light mode",
  },
  fr: {
    dark: "Passer en mode sombre",
    light: "Passer en mode clair",
  },
});
