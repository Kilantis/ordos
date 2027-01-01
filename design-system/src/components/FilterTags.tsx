import { SearchField } from "./SearchField";
import { FilterBar, FilterChip } from "./FilterBar";
import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent, ReactElement, ReactNode } from "react";

import { createPortal } from "react-dom";
import { defineMessages, useMessages } from "../i18n";
import { Filter, ChevronRight } from "./icons";
import { useOutsideClose, usePopoverPosition } from "./popover-hooks";
import { isComposing } from "./composition";

export interface FilterTagField {
  key: string;
  label: string;
  // Fixed choices for this field; omitted for a free-text value.
  options?: { value: string; label: string }[];
  placeholder?: string;
  // Use this field for text entered without a prefix.
  default?: boolean;
}

export interface FilterTag {
  field: string;
  value: string;
}

interface FilterTagsProps {
  fields: FilterTagField[];
  tags: FilterTag[];
  onChange: (tags: FilterTag[]) => void;
  label?: string;
  trailing?: ReactNode;
}

export function FilterTags(props: FilterTagsProps): ReactElement {
  const field = props.fields[0];
  if (props.fields.length === 1 && !field.options)
    return <SingleSearch {...props} field={field} />;
  return <TagSearch {...props} />;
}

function SingleSearch({
  field,
  tags,
  onChange,
  label,
  trailing,
}: FilterTagsProps & { field: FilterTagField }): ReactElement {
  const text = useMessages(messages);
  const current = tags.find((tag) => tag.field === field.key)?.value ?? "";
  const [value, setValue] = useState(current);
  useEffect(() => setValue(current), [current]);
  return (
    <section className="ds-filter-tags" aria-label={label ?? text.search}>
      <FilterBar
        search={
          <SearchField
            label={text.search}
            placeholder={
              field.placeholder ?? text.searchField(field.label.toLowerCase())
            }
            value={value}
            onValueChange={(next) => {
              setValue(next);
              if (!next && current) onChange([]);
            }}
            onSubmit={(next) =>
              onChange(
                next.trim() ? [{ field: field.key, value: next.trim() }] : [],
              )
            }
          />
        }
        controls={trailing}
      />
    </section>
  );
}

type FilterError =
  | { type: "missingField" }
  | { type: "unknownField"; field: string }
  | { type: "missingValue"; field: string }
  | { type: "unknownValue"; field: string; value: string };

// One value per field; adding the same field replaces its previous value.
function TagSearch({
  fields,
  tags,
  onChange,
  label,
  trailing,
}: FilterTagsProps): ReactElement {
  const text = useMessages(messages);
  const [value, setValue] = useState("");
  const [error, setError] = useState<FilterError>();
  const errorMessage = !error
    ? undefined
    : error.type === "missingField"
      ? text.typeFilter(fields[0]?.key)
      : error.type === "unknownField"
        ? text.unknownField(error.field)
        : error.type === "missingValue"
          ? text.typeValue(error.field)
          : text.unknownValue(
              error.value,
              fields.find((field) => field.key === error.field)?.label ?? error.field,
            );
  const listId = useId();
  const defaultField = fields.find((field) => field.default);
  const [open, setOpen] = useState(false);
  const [showAll, setShowAll] = useState(false);
  const [active, setActive] = useState(-1);
  const anchor = useRef<HTMLElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const surface = useRef<HTMLDivElement>(null);
  const position = usePopoverPosition(anchor, surface, open, {
    align: "start",
  });
  useOutsideClose([anchor, surface], open, () => setOpen(false));

  useEffect(() => {
    if (open && active >= 0)
      document
        .getElementById(`${listId}-${active}`)
        ?.scrollIntoView?.({ block: "nearest" });
  }, [active, open, listId]);

  const at = value.indexOf(":");
  const typedField = at >= 0 ? value.slice(0, at) : "";
  const field = showAll ? undefined : fields.find((field) => field.key === typedField);
  const query = showAll
    ? ""
    : (field ? value.slice(at + 1) : value).trim().toLowerCase();
  const choices = field?.options
    ? field.options
        .filter(
          (option) =>
            option.label.toLowerCase().includes(query) ||
            option.value.toLowerCase().includes(query),
        )
        .map((option) => ({
          key: option.value,
          label: option.label,
          choose: () => commit(`${field.key}:${option.value}`),
          next: false,
        }))
    : field
      ? query
        ? [
            {
              key: "apply",
              label: text.apply(field.label, value.slice(at + 1).trim()),
              choose: () => commit(value),
              next: false,
            },
          ]
        : []
      : fields
          .filter(
            (one) =>
              !query ||
              one.label.toLowerCase().includes(query) ||
              one.key.toLowerCase().includes(query),
          )
          .map((one) => ({
            key: `field:${one.key}`,
            label: one.label,
            next: true,
            choose: () => {
              setValue(`${one.key}:`);
              setError(undefined);
              setShowAll(false);
              setActive(-1);
              input.current?.focus();
            },
          }));
  if (!field && !showAll && value.trim() && defaultField)
    choices.push({
      key: "search",
      label: text.searchValue(value.trim()),
      choose: () => commit(`${defaultField.key}:${value}`),
      next: false,
    });

  function commit(raw: string): void {
    const written = raw.trim();
    if (written === "") return;
    const split = written.indexOf(":");
    const field =
      split >= 0 ? written.slice(0, split).trim() : defaultField?.key;
    const fieldValue = split >= 0 ? written.slice(split + 1).trim() : written;
    if (field === undefined) {
      setError({ type: "missingField" });
      return;
    }
    const found = fields.find((one) => one.key === field);
    if (found === undefined) {
      setError({ type: "unknownField", field });
      return;
    }
    if (fieldValue === "") {
      setError({ type: "missingValue", field });
      return;
    }
    if (
      found.options &&
      !found.options.some((option) => option.value === fieldValue)
    ) {
      setError({ type: "unknownValue", field, value: fieldValue });
      return;
    }
    onChange([
      ...tags.filter((tag) => tag.field !== field),
      { field, value: fieldValue },
    ]);
    setValue("");
    setError(undefined);
    setOpen(false);
    setActive(-1);
    input.current?.focus();
  }

  function submit(event: FormEvent): void {
    event.preventDefault();
    commit(value);
  }

  return (
    <section
      ref={anchor}
      className="ds-filter-tags"
      aria-label={label ?? text.filters}
    >
      <FilterBar
        search={
          <form className="ds-filter-tags__add" onSubmit={submit}>
            <SearchField
              label={text.filter}
              inputRef={input}
              autoComplete="off"
              role="combobox"
              aria-expanded={open}
              aria-controls={open ? listId : undefined}
              aria-autocomplete="list"
              aria-activedescendant={
                open && active >= 0 ? `${listId}-${active}` : undefined
              }
              onFocus={() => {
                setOpen(true);
                setShowAll(false);
              }}
              onKeyDown={(event) => {
                if (isComposing(event)) return;
                if (
                  event.key === "Backspace" &&
                  value === "" &&
                  tags.length > 0
                ) {
                  event.preventDefault();
                  onChange(tags.slice(0, -1));
                  setError(undefined);
                  setOpen(false);
                  setActive(-1);
                } else if (event.key === "Escape" || event.key === "Tab") {
                  setOpen(false);
                  setActive(-1);
                } else if (
                  event.key === "ArrowDown" ||
                  event.key === "ArrowUp"
                ) {
                  event.preventDefault();
                  setOpen(true);
                  setActive((current) =>
                    choices.length
                      ? current < 0
                        ? event.key === "ArrowDown"
                          ? 0
                          : choices.length - 1
                        : (current +
                            (event.key === "ArrowDown" ? 1 : -1) +
                            choices.length) %
                          choices.length
                      : -1,
                  );
                } else if (
                  event.key === "Enter" &&
                  open &&
                  active >= 0 &&
                  choices[active]
                ) {
                  event.preventDefault();
                  choices[active].choose();
                }
              }}
              value={value}
              placeholder={
                defaultField?.placeholder ??
                (defaultField
                  ? text.searchField(defaultField.label.toLowerCase())
                  : text.filterPlaceholder)
              }
              tags={
                tags.length
                  ? tags.map((tag) => {
                      const field = fields.find((one) => one.key === tag.field);
                      const valueLabel =
                        field?.options?.find(
                          (option) => option.value === tag.value,
                        )?.label ?? tag.value;
                      return (
                        <FilterChip
                          key={tag.field}
                          label={field?.label ?? tag.field}
                          value={valueLabel}
                          removeLabel={text.removeFilter(
                            field?.label ?? tag.field,
                            valueLabel,
                          )}
                          onRemove={() =>
                            onChange(
                              tags.filter((one) => one.field !== tag.field),
                            )
                          }
                        />
                      );
                    })
                  : undefined
              }
              aria-describedby={error ? `${listId}-error` : undefined}
              onValueChange={(next) => {
                setValue(next);
                setError(undefined);
                setOpen(true);
                setShowAll(false);
                setActive(-1);
              }}
            />
          </form>
        }
        controls={
          <>
            {fields.length > 1 && (
              <button
                className="ds-icon-button"
                type="button"
                aria-label={text.chooseFilter}
                aria-expanded={open}
                aria-controls={open ? listId : undefined}
                onClick={() => {
                  const next = !(open && showAll);
                  input.current?.focus();
                  setOpen(next);
                  setShowAll(true);
                  setActive(-1);
                }}
              >
                <Filter />
              </button>
            )}
            {trailing}
          </>
        }
      >
        {error && (
          <p
            role="alert"
            className="ds-filter-tags__error"
            id={`${listId}-error`}
          >
            {errorMessage}
          </p>
        )}
      </FilterBar>
      {open &&
        createPortal(
          <div
            ref={surface}
            className="ds-popover__surface ds-filter-suggestions"
            style={{
              top: position?.top ?? 0,
              left: position?.left ?? 0,
              maxHeight: position?.maxHeight,
              visibility: position ? undefined : "hidden",
            }}
          >
            {field && (
              <button
                type="button"
                className="ds-filter-suggestions__back"
                onMouseDown={(event) => event.preventDefault()}
                onClick={() => {
                  setShowAll(true);
                  setActive(-1);
                  input.current?.focus();
                }}
              >
                {`← ${text.allProperties}`}
              </button>
            )}
            <div className="ds-filter-suggestions__heading">
              {field?.label ?? text.addFilter}
            </div>
            <div id={listId} role="listbox" aria-label={text.suggestions}>
              {choices.map((choice, index) => (
                <button
                  key={choice.key}
                  id={`${listId}-${index}`}
                  type="button"
                  role="option"
                  aria-selected={active === index}
                  tabIndex={-1}
                  className="ds-menu__item"
                  onMouseDown={(event) => event.preventDefault()}
                  onClick={choice.choose}
                >
                  {choice.label}
                  {choice.next && <ChevronRight size={14} />}
                </button>
              ))}
            </div>
            {!choices.length && (
              <p className="ds-filter-suggestions__empty">
                {field && !field.options
                  ? text.enterValue(field.label.toLowerCase())
                  : text.noMatch}
              </p>
            )}
          </div>,
          anchor.current?.closest("dialog") ?? document.body,
        )}
    </section>
  );
}

const messages = defineMessages({
  en: {
    search: "Search",
    searchField: (field: string) => `Search ${field}…`,
    filters: "Filters",
    filter: "Filter",
    filterPlaceholder: "Filter…",
    apply: (field: string, value: string) => `Apply ${field}: ${value}`,
    searchValue: (value: string) => `Search “${value}”`,
    typeFilter: (field: string | undefined) =>
      `Type a filter as field:value, for example ${field}:value.`,
    unknownField: (field: string) => `"${field}" is not a filter field.`,
    typeValue: (field: string) => `Enter a value after “${field}:”.`,
    unknownValue: (value: string, field: string) =>
      `"${value}" is not a value for ${field}.`,
    removeFilter: (field: string, value: string) =>
      `Remove filter ${field}:${value}`,
    chooseFilter: "Choose filter",
    allProperties: "All properties",
    addFilter: "Add a filter",
    suggestions: "Filter suggestions",
    enterValue: (field: string) => `Enter ${field} in the search field.`,
    noMatch: "No matching values.",
  },
  fr: {
    search: "Rechercher",
    searchField: (field) => `Rechercher par ${field}…`,
    filters: "Filtres",
    filter: "Filtre",
    filterPlaceholder: "Filtrer…",
    apply: (field, value) => `Appliquer ${field} : ${value}`,
    searchValue: (value) => `Rechercher « ${value} »`,
    typeFilter: (field) =>
      `Saisissez un filtre sous la forme champ:valeur, par exemple ${field}:valeur.`,
    unknownField: (field) => `« ${field} » n'est pas un champ de filtre.`,
    typeValue: (field) => `Saisissez une valeur après « ${field}: ».`,
    unknownValue: (value, field) =>
      `« ${value} » n'est pas une valeur valide pour « ${field} ».`,
    removeFilter: (field, value) => `Retirer le filtre ${field}:${value}`,
    chooseFilter: "Choisir un filtre",
    allProperties: "Toutes les propriétés",
    addFilter: "Ajouter un filtre",
    suggestions: "Suggestions de filtres",
    enterValue: (field) =>
      `Saisissez une valeur pour ${field} dans le champ de recherche.`,
    noMatch: "Aucune valeur correspondante.",
  },
});
