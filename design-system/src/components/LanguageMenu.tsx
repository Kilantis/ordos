import type { ReactElement } from "react";
import { defineMessages, setLanguage, useLanguage, useMessages } from "../i18n";
import { ChevronDown } from "./icons";
import { Menu } from "./Menu";

/** Shows the current language and offers English and French. */
export function LanguageMenu(): ReactElement {
  const language = useLanguage();
  const text = useMessages(messages);
  const current = text.current(names[language]);
  return (
    <Menu
      label={text.language}
      items={(["en", "fr"] as const).map((option) => ({
        key: option,
        label: names[option],
        lang: option,
        checked: option === language,
        onSelect: () => setLanguage(option),
      }))}
      renderTrigger={(props) => (
        <button
          className="ds-language-trigger"
          aria-label={current}
          title={current}
          {...props}
        >
          {language.toUpperCase()}
          <ChevronDown size={14} />
        </button>
      )}
    />
  );
}

/** Each language is named in itself. */
const names = { en: "English", fr: "Français" };

const messages = defineMessages({
  en: {
    language: "Language",
    current: (name: string) => `Language: ${name}`,
  },
  fr: {
    language: "Langue",
    current: (name) => `Langue : ${name}`,
  },
});
