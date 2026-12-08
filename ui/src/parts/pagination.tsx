import { useEffect, useState } from "react";
import { Pagination as PageNavigation } from "../../../design-system/src/components/Pagination";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";

export const pageSizes = [20, 50, 100, 200] as const;

const defaultPageSize = 50;

// Store only server cursors, never a second copy of the result set. The page
// size travels with the cursor stack, since mixing sizes across a cursor
// chain is meaningless; changing it resets to page 1.
interface Position {
  scope: string;
  cursors: string[];
  limit: number;
}
const savedPositions = new Map<string, Position>();

export function clearPagePositions() {
  savedPositions.clear();
}

export function usePageCursor(
  scope: string,
  initialLimit = defaultPageSize,
  persistenceKey?: string,
) {
  const [position, setPosition] = useState<Position>(() => {
    const saved = persistenceKey
      ? savedPositions.get(persistenceKey)
      : undefined;
    return saved?.scope === scope
      ? saved
      : { scope, cursors: [], limit: initialLimit };
  });
  useEffect(() => {
    if (persistenceKey) savedPositions.set(persistenceKey, position);
  }, [persistenceKey, position]);
  if (position.scope !== scope)
    setPosition({ scope, cursors: [], limit: position.limit });
  const cursors = position.scope === scope ? position.cursors : [];
  const limit = position.limit;
  return {
    cursor: cursors.at(-1),
    page: cursors.length + 1,
    limit,
    previous: () =>
      setPosition({ scope, cursors: cursors.slice(0, -1), limit }),
    next: (cursor: string) =>
      setPosition({ scope, cursors: [...cursors, cursor], limit }),
    setLimit: (next: number) =>
      setPosition({ scope, cursors: [], limit: next }),
  };
}

export function Pagination({
  position,
  next,
  rowCount,
  label,
}: {
  position: ReturnType<typeof usePageCursor>;
  next?: string;
  rowCount?: number;
  label?: string;
}) {
  const text = useMessages(messages);
  return (
    <PageNavigation
      label={label ?? text.label}
      page={position.page}
      rowCount={rowCount}
      pageSize={position.limit}
      pageSizeOptions={[...pageSizes]}
      onPageSizeChange={position.setLimit}
      hasPrevious={position.page > 1}
      hasNext={!!next}
      onPrevious={position.previous}
      onNext={() => {
        if (next) position.next(next);
      }}
      labels={{
        pageSize: text.pageSize,
        previous: text.previous,
        next: text.next,
      }}
    />
  );
}

const messages = defineMessages({
  en: {
    label: "Pagination",
    pageSize: "Rows",
    previous: "Previous page",
    next: "Next page",
  },
  fr: {
    label: "Pagination",
    pageSize: "Lignes",
    previous: "Page précédente",
    next: "Page suivante",
  },
});
