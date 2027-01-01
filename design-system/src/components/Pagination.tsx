import { useId, type ReactElement } from "react";
import { defineMessages, useMessages } from "../i18n";
import { IconButton } from "./IconButton";
import { ChevronLeft, ChevronRight } from "./icons";

export interface PaginationLabels {
  previous: string;
  next: string;
  pageSize: string;
  rows: string;
  page: string;
  of: string;
}

const messages = defineMessages({
  en: {
    label: "Pagination",
    previous: "Previous",
    next: "Next",
    pageSize: "Rows per page",
    row: "row",
    rows: "rows",
    page: "Page",
    of: "of",
  },
  fr: {
    label: "Pagination",
    previous: "Précédent",
    next: "Suivant",
    pageSize: "Lignes par page",
    row: "ligne",
    rows: "lignes",
    page: "Page",
    of: "sur",
  },
});

export interface PaginationProps {
  /** Accessible name of the navigation landmark. */
  label?: string;
  /** Page numbers start at 1. Omit this for cursor pagination. */
  page?: number;
  pageSize: number;
  pageSizeOptions?: number[];
  onPageSizeChange?: (pageSize: number) => void;
  hasPrevious: boolean;
  hasNext: boolean;
  onPrevious: () => void;
  onNext: () => void;
  /** Only when the server actually returned a total. Never computed here. */
  total?: number;
  /** Number of rows returned, which may be less than pageSize on the last page. */
  rowCount?: number;
  labels?: Partial<PaginationLabels>;
}

export function Pagination({
  label,
  page,
  pageSize,
  pageSizeOptions,
  onPageSizeChange,
  hasPrevious,
  hasNext,
  onPrevious,
  onNext,
  total,
  rowCount,
  labels,
}: PaginationProps): ReactElement {
  const text = { ...useMessages(messages), ...labels };
  const sizeId = useId();

  let range: string | undefined;
  if (page !== undefined && rowCount !== undefined && rowCount > 0) {
    const first = (page - 1) * pageSize + 1;
    const last = first + rowCount - 1;
    range =
      total === undefined
        ? `${first}–${last}`
        : `${first}–${last} ${text.of} ${total}`;
  } else if (rowCount !== undefined) {
    const unit = labels?.rows ?? (rowCount === 1 ? text.row : text.rows);
    range = `${rowCount} ${unit}`;
  } else if (page !== undefined) {
    range = `${text.page} ${page}`;
  }

  return (
    <nav className="ds-pagination" aria-label={label ?? text.label}>
      {onPageSizeChange !== undefined && pageSizeOptions !== undefined && (
        <div className="ds-pagination__size">
          <label htmlFor={sizeId}>{text.pageSize}</label>
          <select
            id={sizeId}
            value={pageSize}
            onChange={(event) => onPageSizeChange(Number(event.target.value))}
          >
            {pageSizeOptions.map((option) => (
              <option key={option} value={option}>
                {option}
              </option>
            ))}
          </select>
        </div>
      )}
      {range !== undefined && (
        <span className="ds-pagination__range">{range}</span>
      )}
      <div className="ds-pagination__controls">
        <IconButton
          label={text.previous}
          onClick={onPrevious}
          disabled={!hasPrevious}
        >
          <ChevronLeft />
        </IconButton>
        <IconButton label={text.next} onClick={onNext} disabled={!hasNext}>
          <ChevronRight />
        </IconButton>
      </div>
    </nav>
  );
}
