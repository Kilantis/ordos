import { useRef, useState } from "react";

const MIN = 80;
const MAX = 1200;

export function useColumnWidths() {
  const table = useRef<HTMLTableElement>(null);
  const [widths, setWidths] = useState<Record<string, number>>({});
  const [tableWidth, setTableWidth] = useState<number>();
  const drag = useRef<{
    key: string;
    x: number;
    width: number;
    total: number;
    widths: Record<string, number>;
  } | null>(null);

  function measure(key: string) {
    const measured: Record<string, number> = {};
    for (const cell of table.current?.querySelectorAll<HTMLTableCellElement>(
      "th[data-column]",
    ) ?? []) {
      const width = cell.getBoundingClientRect().width;
      if (width > 0) measured[cell.dataset.column!] = width;
    }
    return {
      key,
      width: measured[key] ?? widths[key] ?? 160,
      total: table.current?.getBoundingClientRect().width || 160,
      widths: measured,
    };
  }
  function update(base: ReturnType<typeof measure>, next: number) {
    const width = Math.min(MAX, Math.max(MIN, Math.round(next)));
    setWidths({ ...widths, ...base.widths, [base.key]: width });
    setTableWidth(base.total + width - base.width);
  }
  function reset() {
    setWidths({});
    setTableWidth(undefined);
    drag.current = null;
  }
  return {
    table,
    widths,
    tableWidth,
    reset,
    min: MIN,
    max: MAX,
    start(key: string, x: number) {
      drag.current = { ...measure(key), x };
    },
    move(x: number) {
      if (drag.current)
        update(drag.current, drag.current.width + x - drag.current.x);
    },
    stop() {
      drag.current = null;
    },
    adjust(key: string, delta: number) {
      const base = measure(key);
      update(base, base.width + delta);
    },
  };
}
