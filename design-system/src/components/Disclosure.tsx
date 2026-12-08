import { useId, useState, type ReactElement, type ReactNode } from "react";
import { ChevronDown, ChevronRight } from "./icons";

export interface DisclosureProps {
  title: ReactNode;
  children: ReactNode;
  defaultOpen?: boolean;
  /** Control the state from outside, e.g. to expand every step at once. */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** Reordering or removal controls; they sit outside the toggle button. */
  actions?: ReactNode;
}

export function Disclosure({
  title,
  children,
  defaultOpen = false,
  open,
  onOpenChange,
  actions,
}: DisclosureProps): ReactElement {
  const [internal, setInternal] = useState(defaultOpen);
  const expanded = open ?? internal;
  const id = useId();

  function toggle(): void {
    const next = !expanded;
    setInternal(next);
    onOpenChange?.(next);
  }

  return (
    <section className="ds-disclosure" data-open={expanded || undefined}>
      <div className="ds-disclosure__head">
        <button
          type="button"
          className="ds-disclosure__toggle"
          aria-expanded={expanded}
          aria-controls={id}
          onClick={toggle}
        >
          <span className="ds-disclosure__chevron" aria-hidden="true">
            {expanded ? <ChevronDown /> : <ChevronRight />}
          </span>
          {title}
        </button>
        {actions !== undefined && (
          <div className="ds-disclosure__actions">{actions}</div>
        )}
      </div>
      <div id={id} className="ds-disclosure__body" hidden={!expanded}>
        {children}
      </div>
    </section>
  );
}
