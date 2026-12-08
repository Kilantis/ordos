/** Selection is page-scoped: it holds the keys of rows on the page that is
 *  displayed, and the application clears it whenever the query or the page
 *  changes. These helpers keep Table and RowList behaving identically. */

export type PageSelection = "none" | "some" | "all";

export function selectionState(
  selected: readonly string[],
  pageKeys: readonly string[],
): PageSelection {
  if (pageKeys.length === 0) return "none";
  const onPage = pageKeys.filter((key) => selected.includes(key)).length;
  if (onPage === 0) return "none";
  return onPage === pageKeys.length ? "all" : "some";
}

export function toggleRow(selected: readonly string[], key: string): string[] {
  return selected.includes(key)
    ? selected.filter((candidate) => candidate !== key)
    : [...selected, key];
}

/** Select-all covers the loaded page only; it never claims rows the server has
 *  not sent. */
export function toggleAll(
  selected: readonly string[],
  pageKeys: readonly string[],
): string[] {
  return selectionState(selected, pageKeys) === "all"
    ? selected.filter((key) => !pageKeys.includes(key))
    : [...selected, ...pageKeys.filter((key) => !selected.includes(key))];
}

/** True when the click landed on something interactive, so the row's own
 *  background action must not also fire. */
export function fromInteractiveElement(target: EventTarget | null): boolean {
  return (
    target instanceof Element &&
    target.closest(
      "a,button,input,select,textarea,label,[role='menuitem'],[role='option']",
    ) !== null
  );
}
