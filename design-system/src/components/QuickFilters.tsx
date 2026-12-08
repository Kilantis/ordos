import type { ReactElement } from "react";
import { defineMessages, useMessages } from "../i18n";
import type { StatusTone } from "./Status";

const messages = defineMessages({
  en: { label: "Quick filters" },
  fr: { label: "Filtres rapides" },
});

export interface QuickFilterOption {
  value: string;
  label: string;
  /** Only pass a count the server actually aggregated. A count of the loaded
   *  page presented as a total would be a lie; leaving it out is fine. */
  count?: number;
  tone?: StatusTone;
}

export interface QuickFiltersProps {
  options: QuickFilterOption[];
  /** Nothing is selected to begin with; selecting several widens the query. */
  selected: string[];
  onChange: (selected: string[]) => void;
  label?: string;
}

export function QuickFilters({
  options,
  selected,
  onChange,
  label,
}: QuickFiltersProps): ReactElement {
  const text = useMessages(messages);
  return (
    <div className="ds-quick-filters" role="group" aria-label={label ?? text.label}>
      {options.map((option) => {
        const active = selected.includes(option.value);
        return (
          <button
            key={option.value}
            type="button"
            className="ds-quick-filter"
            data-tone={option.tone}
            aria-pressed={active}
            onClick={() =>
              onChange(
                active
                  ? selected.filter((value) => value !== option.value)
                  : [...selected, option.value],
              )
            }
          >
            {option.label}
            {option.count !== undefined && (
              <span className="ds-quick-filter__count">{option.count}</span>
            )}
          </button>
        );
      })}
    </div>
  );
}
