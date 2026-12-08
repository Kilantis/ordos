import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { LanguageMenu } from "./components/LanguageMenu";
import { RowList } from "./components/RowList";
import { QuickFilters } from "./components/QuickFilters";
import { SelectionActions } from "./components/SelectionActions";
import {
  currentLanguage,
  defineMessages,
  setLanguage,
  startLanguage,
  useMessages,
} from "./i18n";

const messages = defineMessages({
  en: { greeting: "Hello" },
  fr: { greeting: "Bonjour" },
});

function Greeting() {
  return <p>{useMessages(messages).greeting}</p>;
}

afterEach(() => {
  setLanguage("en");
  localStorage.clear();
  vi.restoreAllMocks();
});

test("the menu shows the current language, translates texts and keeps the choice", () => {
  startLanguage("test-language");
  render(
    <>
      <Greeting />
      <LanguageMenu />
    </>,
  );
  expect(screen.getByText("Hello")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Language: English" }));
  expect(
    screen
      .getByRole("menuitemradio", { name: "English" })
      .getAttribute("aria-checked"),
  ).toBe("true");
  fireEvent.click(screen.getByRole("menuitemradio", { name: "Français" }));
  expect(screen.getByText("Bonjour")).toBeTruthy();
  expect(document.documentElement.lang).toBe("fr");
  expect(localStorage.getItem("test-language")).toBe("fr");
  const trigger = screen.getByRole("button", { name: "Langue : Français" });
  expect(trigger.textContent).toBe("FR");
  fireEvent.click(trigger);
  expect(
    screen
      .getByRole("menuitemradio", { name: "Français" })
      .getAttribute("aria-checked"),
  ).toBe("true");
});

test("the saved choice wins over the browser language", () => {
  const browser = vi.spyOn(navigator, "language", "get");
  browser.mockReturnValue("fr-FR");
  startLanguage("test-language");
  expect(currentLanguage()).toBe("fr");
  localStorage.setItem("test-language", "en");
  startLanguage("test-language");
  expect(currentLanguage()).toBe("en");
  localStorage.clear();
  browser.mockReturnValue("de-DE");
  startLanguage("test-language");
  expect(currentLanguage()).toBe("en");
});

test("collection controls follow language changes and preserve supplied labels", () => {
  const controls = (custom: boolean) => <>
    <RowList rows={[{ id: "one" }]} rowKey={row => row.id} title={row => row.id}
      selectable labels={custom ? { selectRow: "Choose item", selectPage: "Choose page" } : undefined} />
    <QuickFilters options={[]} selected={[]} onChange={() => {}}
      label={custom ? "States" : undefined} />
    <SelectionActions count={2} onClear={() => {}}
      clearLabel={custom ? "Reset" : undefined}
      countLabel={custom ? n => `${n} items` : undefined} />
  </>;
  const view = render(controls(false));
  expect(screen.getByRole("checkbox", { name: "Select row" })).toBeTruthy();
  act(() => setLanguage("fr"));
  expect(screen.getByRole("checkbox", { name: "Sélectionner la ligne" })).toBeTruthy();
  expect(screen.getByRole("checkbox", { name: "Sélectionner toutes les lignes de cette page" })).toBeTruthy();
  expect(screen.getByRole("group", { name: "Filtres rapides" })).toBeTruthy();
  expect(screen.getByRole("group", { name: "2 sélectionnés" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Effacer la sélection" })).toBeTruthy();
  view.rerender(controls(true));
  expect(screen.getByRole("checkbox", { name: "Choose item" })).toBeTruthy();
  expect(screen.getByRole("checkbox", { name: "Choose page" })).toBeTruthy();
  expect(screen.getByRole("group", { name: "States" })).toBeTruthy();
  expect(screen.getByRole("group", { name: "2 items" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Reset" })).toBeTruthy();
});
