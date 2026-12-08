import type { ReactElement } from "react";
import { defineMessages, useMessages } from "../i18n";
import { Button } from "./Button";
import { Popover } from "./Popover";
import { Display } from "./icons";
import type { Sort } from "./Table";

export type Density = "comfortable" | "compact";

export interface DisplayColumn {
  key: string;
  label: string;
  /** Columns the reader may not hide, such as the identity column. */
  fixed?: boolean;
}

export interface DisplayMenuLabels {
  title: string;
  columns: string;
  showAll: string;
  hideAll: string;
  sort: string;
  density: string;
  comfortable: string;
  compact: string;
  ascending: string;
  descending: string;
}

const messages = defineMessages({
  en: {
    title: "Display",
    columns: "Columns",
    showAll: "Show all",
    hideAll: "Hide all",
    sort: "Sort",
    density: "Density",
    comfortable: "Comfortable",
    compact: "Compact",
    ascending: "Ascending",
    descending: "Descending",
  },
  fr: {
    title: "Affichage",
    columns: "Colonnes",
    showAll: "Tout afficher",
    hideAll: "Tout masquer",
    sort: "Tri",
    density: "Densité",
    comfortable: "Confortable",
    compact: "Compacte",
    ascending: "Croissant",
    descending: "Décroissant",
  },
});

export interface DisplayMenuProps {
  columns?: DisplayColumn[];
  /** Keys of the visible columns. Local presentation state, not a query. */
  visibleColumns?: string[];
  onVisibleColumnsChange?: (keys: string[]) => void;
  /** Only the fields the collection endpoint can sort on. */
  sortOptions?: { field: string; label: string }[];
  sort?: Sort | null;
  onSortChange?: (sort: Sort) => void;
  density?: Density;
  onDensityChange?: (density: Density) => void;
  labels?: Partial<DisplayMenuLabels>;
}

export function DisplayMenu({
  columns,
  visibleColumns = [],
  onVisibleColumnsChange,
  sortOptions,
  sort = null,
  onSortChange,
  density,
  onDensityChange,
  labels,
}: DisplayMenuProps): ReactElement {
  const text = { ...useMessages(messages), ...labels };

  return (
    <Popover
      label={text.title}
      renderTrigger={(props) => (
        <button
          className="ds-icon-button"
          aria-label={text.title}
          title={text.title}
          {...props}
        >
          <Display />
        </button>
      )}
    >
      <div className="ds-display-menu">
        {columns !== undefined && onVisibleColumnsChange !== undefined && (
          <fieldset className="ds-display-menu__group">
            <legend>{text.columns}</legend>
            <div>
              <Button
                variant="quiet"
                onClick={() =>
                  onVisibleColumnsChange(columns.map((column) => column.key))
                }
              >
                {text.showAll}
              </Button>
              <Button
                variant="quiet"
                onClick={() =>
                  onVisibleColumnsChange(
                    columns
                      .filter((column) => column.fixed)
                      .map((column) => column.key),
                  )
                }
              >
                {text.hideAll}
              </Button>
            </div>
            <div className="ds-display-menu__columns">
              {columns.map((column) => (
                <button
                  type="button"
                  className="ds-display-menu__column"
                  key={column.key}
                  disabled={column.fixed}
                  aria-pressed={
                    column.fixed === true || visibleColumns.includes(column.key)
                  }
                  onClick={() =>
                    onVisibleColumnsChange(
                      visibleColumns.includes(column.key)
                        ? visibleColumns.filter((key) => key !== column.key)
                        : [...visibleColumns, column.key],
                    )
                  }
                >
                  {column.label}
                </button>
              ))}
            </div>
          </fieldset>
        )}
        {sortOptions !== undefined && onSortChange !== undefined && (
          <fieldset className="ds-display-menu__group">
            <legend>{text.sort}</legend>
            <div className="ds-display-menu__choices">
              {sortOptions.map((option) => (
                <Button
                  key={option.field}
                  variant="quiet"
                  aria-pressed={(sort?.field ?? "") === option.field}
                  onClick={() =>
                    onSortChange({
                      field: option.field,
                      direction: sort?.direction ?? "asc",
                    })
                  }
                >
                  {option.label}
                </Button>
              ))}
            </div>
            {sort && (
              <div
                className="ds-display-menu__choices"
                role="group"
                aria-label={text.sort}
              >
                {(["asc", "desc"] as const).map((direction) => (
                  <Button
                    key={direction}
                    variant="quiet"
                    aria-pressed={sort.direction === direction}
                    onClick={() => onSortChange({ ...sort, direction })}
                  >
                    {direction === "asc" ? text.ascending : text.descending}
                  </Button>
                ))}
              </div>
            )}
          </fieldset>
        )}
        {density !== undefined && onDensityChange !== undefined && (
          <fieldset className="ds-display-menu__group">
            <legend>{text.density}</legend>
            <div className="ds-display-menu__choices">
              {(["comfortable", "compact"] as const).map((option) => (
                <Button
                  key={option}
                  variant="quiet"
                  aria-pressed={density === option}
                  onClick={() => onDensityChange(option)}
                >
                  {option === "comfortable" ? text.comfortable : text.compact}
                </Button>
              ))}
            </div>
          </fieldset>
        )}
      </div>
    </Popover>
  );
}
