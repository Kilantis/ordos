import {
  useEffect,
  type CSSProperties,
  type ReactElement,
  type ReactNode,
} from "react";
import { defineMessages, useMessages } from "../i18n";
import { useColumnWidths } from "./column-widths";
import { Button } from "./Button";
import { Menu } from "./Menu";
import { useMediaQuery } from "./popover-hooks";
import { Checkbox } from "./Checkbox";
import { ChevronDown, ChevronUp } from "./icons";
import {
  fromInteractiveElement,
  selectionState,
  toggleAll,
  toggleRow,
} from "./selection";

export interface Sort {
  /** The server's field name, not a column index. */
  field: string;
  direction: "asc" | "desc";
}

export interface Column<Row> {
  /** Column id; when `sortable` it is the field name sent to the server. */
  key: string;
  header: ReactNode;
  cell: (row: Row) => ReactNode;
  /** Only mark a column sortable when the collection endpoint sorts on it. */
  sortable?: boolean;
  align?: "start" | "end";
  width?: string;
  /** Hidden on narrow screens; the value stays available in the detail view. */
  secondary?: boolean;
}

export interface TableLabels {
  selectRow: string;
  selectPage: string;
  sortedAscending: string;
  sortedDescending: string;
  actions: string;
  sort: string;
  resizeColumn: string;
}

const messages = defineMessages({
  en: {
    selectRow: "Select row",
    selectPage: "Select all rows on this page",
    sortedAscending: "sorted ascending",
    sortedDescending: "sorted descending",
    actions: "Actions",
    sort: "Sort",
    sortedBy: (sort: string, column: string, direction: string) =>
      `${sort}: ${column} (${direction})`,
    resizeColumn: "Resize column",
    resizeHint: "Drag to resize; double-click to reset widths",
  },
  fr: {
    selectRow: "Sélectionner la ligne",
    selectPage: "Sélectionner toutes les lignes de cette page",
    sortedAscending: "ordre croissant",
    sortedDescending: "ordre décroissant",
    actions: "Actions",
    sort: "Tri",
    sortedBy: (sort, column, direction) => `${sort} : ${column} (${direction})`,
    resizeColumn: "Redimensionner la colonne",
    resizeHint:
      "Faire glisser pour redimensionner ; double-cliquer pour réinitialiser les largeurs",
  },
});

export interface TableProps<Row> {
  columns: Column<Row>[];
  /** The page the server returned, rendered in the order it arrived. */
  rows: Row[];
  rowKey: (row: Row) => string;
  caption?: string;
  sort?: Sort | null;
  /** Required for a sortable column: the caller sends the new query. */
  onSortChange?: (sort: Sort) => void;
  selectable?: boolean;
  selected?: readonly string[];
  onSelectionChange?: (selected: string[]) => void;
  /** Clicking row space that is not interactive, typically to open a preview. */
  onRowActivate?: (row: Row, element: HTMLTableRowElement) => void;
  rowActions?: (row: Row) => ReactNode;
  mobileMetadata?: (row: Row) => ReactNode;
  isRowSelected?: (row: Row) => boolean;
  density?: "comfortable" | "compact";
  appearance?: "rows" | "cards";
  resizable?: boolean;
  empty?: ReactNode;
  labels?: Partial<TableLabels>;
}

export function Table<Row>({
  columns,
  rows,
  rowKey,
  caption,
  sort = null,
  onSortChange,
  selectable = false,
  selected = [],
  onSelectionChange,
  onRowActivate,
  rowActions,
  mobileMetadata,
  isRowSelected,
  density = "comfortable",
  appearance = "rows",
  resizable = true,
  empty,
  labels,
}: TableProps<Row>): ReactElement {
  const sizing = useColumnWidths();
  const columnSet = columns.map((column) => column.key).join("\0");
  const hasRows = rows.length > 0;
  useEffect(() => {
    sizing.reset();
    const container = sizing.table.current?.parentElement;
    if (!container || typeof ResizeObserver === "undefined") return;
    let width = container.getBoundingClientRect().width;
    const observer = new ResizeObserver(() => {
      const next = container.getBoundingClientRect().width;
      if (next !== width) {
        width = next;
        sizing.reset();
      }
    });
    observer.observe(container);
    return () => observer.disconnect();
  }, [columnSet, hasRows]);
  const text = { ...useMessages(messages), ...labels };
  const mobile = useMediaQuery("(max-width: 640px)");
  const sortable = columns.filter((column) => column.sortable);
  const sortedColumn = sortable.find((column) => column.key === sort?.field);
  const columnLabel = (column: Column<Row>): string =>
    typeof column.header === "string" ? column.header : column.key;
  const sortLabel = sortedColumn
    ? text.sortedBy(
        text.sort,
        columnLabel(sortedColumn),
        sort?.direction === "desc"
          ? text.sortedDescending
          : text.sortedAscending,
      )
    : text.sort;
  const pageKeys = rows.map(rowKey);
  const pageState = selectionState(selected, pageKeys);

  function ariaSort(
    column: Column<Row>,
  ): "ascending" | "descending" | "none" | undefined {
    if (column.sortable !== true) return undefined;
    if (sort?.field !== column.key) return "none";
    return sort.direction === "asc" ? "ascending" : "descending";
  }

  if (rows.length === 0 && empty !== undefined) {
    return <div className="ds-table-empty">{empty}</div>;
  }

  return (
    <>
      {mobile && onSortChange && sortable.length > 0 && (
        <div className="ds-table__mobile-sort">
          <Menu
            label={sortLabel}
            align="start"
            renderTrigger={(props) => (
              <Button {...props} variant="quiet">
                {sortLabel}
                <ChevronDown size={14} />
              </Button>
            )}
            items={sortable.flatMap((column) =>
              (["asc", "desc"] as const).map((direction) => ({
                key: `${column.key}-${direction}`,
                label: `${columnLabel(column)} — ${direction === "asc" ? text.sortedAscending : text.sortedDescending}`,
                onSelect: () => onSortChange({ field: column.key, direction }),
              })),
            )}
          />
        </div>
      )}
      <div className="ds-table-scroll">
        <table
          ref={sizing.table}
          className={`ds-table ds-table--${density} ds-table--${appearance}`}
          style={
            sizing.tableWidth
              ? { width: sizing.tableWidth, tableLayout: "fixed" }
              : undefined
          }
        >
          {caption !== undefined && (
            <caption className="ds-visually-hidden">{caption}</caption>
          )}
          <thead>
            <tr>
              {selectable && (
                <th scope="col" className="ds-table__select">
                  <Checkbox
                    label={text.selectPage}
                    hideLabel
                    checked={pageState === "all"}
                    indeterminate={pageState === "some"}
                    onChange={() =>
                      onSelectionChange?.(toggleAll(selected, pageKeys))
                    }
                  />
                </th>
              )}
              {columns.map((column) => (
                <th
                  key={column.key}
                  scope="col"
                  data-column={column.key}
                  data-resized={
                    sizing.widths[column.key] !== undefined || undefined
                  }
                  style={
                    {
                      width: sizing.widths[column.key] ?? column.width,
                      "--column-width":
                        sizing.widths[column.key] === undefined
                          ? undefined
                          : `${sizing.widths[column.key]}px`,
                    } as CSSProperties
                  }
                  aria-sort={ariaSort(column)}
                  data-align={column.align}
                  data-secondary={column.secondary || undefined}
                >
                  {column.sortable === true &&
                  onSortChange !== undefined &&
                  !mobile ? (
                    <button
                      type="button"
                      className="ds-table__sort"
                      onClick={() =>
                        onSortChange({
                          field: column.key,
                          direction:
                            sort?.field === column.key &&
                            sort.direction === "asc"
                              ? "desc"
                              : "asc",
                        })
                      }
                    >
                      {column.header}
                      <span className="ds-table__sort-icon" aria-hidden="true">
                        {sort?.field === column.key ? (
                          sort.direction === "asc" ? (
                            <ChevronUp size={12} />
                          ) : (
                            <ChevronDown size={12} />
                          )
                        ) : (
                          <span className="ds-table__sort-idle">
                            <ChevronUp size={12} />
                          </span>
                        )}
                      </span>
                    </button>
                  ) : (
                    column.header
                  )}
                  {resizable && (
                    <span
                      className="ds-table__resize"
                      role="separator"
                      tabIndex={0}
                      aria-orientation="vertical"
                      aria-label={`${text.resizeColumn} ${columnLabel(column)}`}
                      aria-valuemin={sizing.min}
                      aria-valuemax={sizing.max}
                      aria-valuenow={sizing.widths[column.key] ?? 160}
                      title={text.resizeHint}
                      onFocus={(event) => {
                        const width =
                          event.currentTarget.parentElement?.getBoundingClientRect()
                            .width;
                        if (width)
                          event.currentTarget.setAttribute(
                            "aria-valuenow",
                            String(Math.round(width)),
                          );
                      }}
                      onPointerDown={(event) => {
                        if (event.button !== 0) return;
                        event.preventDefault();
                        event.stopPropagation();
                        event.currentTarget.focus();
                        event.currentTarget.setPointerCapture(event.pointerId);
                        sizing.start(column.key, event.clientX);
                      }}
                      onPointerMove={(event) => sizing.move(event.clientX)}
                      onPointerUp={(event) => {
                        sizing.stop();
                        if (
                          event.currentTarget.hasPointerCapture(event.pointerId)
                        )
                          event.currentTarget.releasePointerCapture(
                            event.pointerId,
                          );
                      }}
                      onPointerCancel={() => sizing.stop()}
                      onLostPointerCapture={() => sizing.stop()}
                      onClick={(event) => event.stopPropagation()}
                      onDoubleClick={() => sizing.reset()}
                      onKeyDown={(event) => {
                        if (
                          event.key === "ArrowLeft" ||
                          event.key === "ArrowRight"
                        ) {
                          event.preventDefault();
                          sizing.adjust(
                            column.key,
                            event.key === "ArrowLeft" ? -16 : 16,
                          );
                        } else if (event.key === "Home") {
                          event.preventDefault();
                          sizing.reset();
                        }
                      }}
                    />
                  )}
                </th>
              ))}
              {rowActions !== undefined && (
                <th scope="col" className="ds-table__actions">
                  <span className="ds-visually-hidden">{text.actions}</span>
                </th>
              )}
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => {
              const key = rowKey(row);
              const rowSelected =
                isRowSelected?.(row) ?? selected.includes(key);
              return (
                <tr
                  key={key}
                  data-selected={rowSelected || undefined}
                  data-activatable={onRowActivate !== undefined || undefined}
                  tabIndex={onRowActivate ? 0 : undefined}
                  onKeyDown={(event) => {
                    if (event.target !== event.currentTarget || !onRowActivate) return;
                    if (event.key === "Enter" || event.key === " ") {
                      event.preventDefault();
                      onRowActivate(row, event.currentTarget);
                    }
                  }}
                  onClick={(event) => {
                    // Portal events bubble through React, even from outside the row.
                    if (!event.currentTarget.contains(event.target as Node)) return;
                    if (fromInteractiveElement(event.target)) return;
                    onRowActivate?.(row, event.currentTarget);
                  }}
                >
                  {selectable && (
                    <td className="ds-table__select">
                      <Checkbox
                        label={text.selectRow}
                        hideLabel
                        checked={selected.includes(key)}
                        onChange={() =>
                          onSelectionChange?.(toggleRow(selected, key))
                        }
                      />
                    </td>
                  )}
                  {columns.map((column, index) => (
                    <td
                      key={column.key}
                      data-align={column.align}
                      data-secondary={column.secondary || undefined}
                    >
                      {column.cell(row)}
                      {index === 0 && mobileMetadata && (
                        <div className="ds-table__mobile-metadata">
                          {mobileMetadata(row)}
                        </div>
                      )}
                    </td>
                  ))}
                  {rowActions !== undefined && (
                    <td className="ds-table__actions">{rowActions(row)}</td>
                  )}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </>
  );
}
