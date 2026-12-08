import type { ReactElement, ReactNode } from "react";
import { defineMessages, useMessages } from "../i18n";
import { Checkbox } from "./Checkbox";
import {
  fromInteractiveElement,
  selectionState,
  toggleAll,
  toggleRow,
} from "./selection";

export interface RowListLabels {
  selectRow: string;
  selectPage: string;
}

const messages = defineMessages({
  en: {
    selectRow: "Select row",
    selectPage: "Select all rows on this page",
  },
  fr: {
    selectRow: "Sélectionner la ligne",
    selectPage: "Sélectionner toutes les lignes de cette page",
  },
});

export interface RowListProps<Row> {
  rows: Row[];
  rowKey: (row: Row) => string;
  /** The application supplies the link that opens the full page. It is a real
   *  link, separate from the card background, so the two gestures do not have
   *  to be nested inside one another. */
  title: (row: Row) => ReactNode;
  status?: (row: Row) => ReactNode;
  /** Identifier, environment or source: the line under the title. */
  context?: (row: Row) => ReactNode;
  /** Date, duration and other secondary metadata. */
  meta?: (row: Row) => ReactNode;
  actions?: (row: Row) => ReactNode;
  /** Clicking card space that is not interactive, typically to open a preview. */
  onRowActivate?: (row: Row) => void;
  selectable?: boolean;
  selected?: readonly string[];
  onSelectionChange?: (selected: string[]) => void;
  /** Header row with the page's select-all box, shown when selectable. */
  showSelectAll?: boolean;
  empty?: ReactNode;
  labels?: Partial<RowListLabels>;
}

export function RowList<Row>({
  rows,
  rowKey,
  title,
  status,
  context,
  meta,
  actions,
  onRowActivate,
  selectable = false,
  selected = [],
  onSelectionChange,
  showSelectAll = true,
  empty,
  labels,
}: RowListProps<Row>): ReactElement {
  const text = { ...useMessages(messages), ...labels };
  const pageKeys = rows.map(rowKey);
  const pageState = selectionState(selected, pageKeys);

  if (rows.length === 0 && empty !== undefined) {
    return <div className="ds-table-empty">{empty}</div>;
  }

  return (
    <div className="ds-row-list">
      {selectable && showSelectAll && (
        <div className="ds-row-list__head">
          <Checkbox
            label={text.selectPage}
            checked={pageState === "all"}
            indeterminate={pageState === "some"}
            onChange={() => onSelectionChange?.(toggleAll(selected, pageKeys))}
          />
        </div>
      )}
      <ul>
        {rows.map((row) => {
          const key = rowKey(row);
          const rowSelected = selected.includes(key);
          return (
            <li
              key={key}
              className="ds-row"
              data-selected={rowSelected || undefined}
              data-activatable={onRowActivate !== undefined || undefined}
              tabIndex={onRowActivate ? 0 : undefined}
              onKeyDown={(event) => {
                if (event.target !== event.currentTarget || !onRowActivate) return;
                if (event.key === "Enter" || event.key === " ") {
                  event.preventDefault();
                  onRowActivate(row);
                }
              }}
              onClick={(event) => {
                // Portal events bubble through React, even from outside the row.
                if (!event.currentTarget.contains(event.target as Node)) return;
                if (fromInteractiveElement(event.target)) return;
                onRowActivate?.(row);
              }}
            >
              {selectable && (
                <Checkbox
                  className="ds-row__select"
                  label={text.selectRow}
                  hideLabel
                  checked={rowSelected}
                  onChange={() => onSelectionChange?.(toggleRow(selected, key))}
                />
              )}
              <div className="ds-row__identity">
                <div className="ds-row__title">{title(row)}</div>
                {context !== undefined && (
                  <div className="ds-row__context">{context(row)}</div>
                )}
              </div>
              {status !== undefined && (
                <div className="ds-row__status">{status(row)}</div>
              )}
              {meta !== undefined && (
                <div className="ds-row__meta">{meta(row)}</div>
              )}
              {actions !== undefined && (
                <div className="ds-row__actions">{actions(row)}</div>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}
