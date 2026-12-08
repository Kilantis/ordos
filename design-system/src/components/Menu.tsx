import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type ReactElement,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { defineMessages, useMessages } from "../i18n";
import { Check, More } from "./icons";
import {
  useOutsideClose,
  usePopoverPosition,
  type PopoverAlign,
} from "./popover-hooks";

export interface MenuItem {
  key: string;
  label: string;
  onSelect: () => void;
  disabled?: boolean;
  /** Renders the item in the red role; the label still names the consequence. */
  danger?: boolean;
  icon?: ReactNode;
  /** Keep the menu open after the choice, for a menu that drills into values. */
  keepOpen?: boolean;
  /** Makes the item one choice of a set; the checked one shows a check mark. */
  checked?: boolean;
  /** Language of the label when it differs from the page's. */
  lang?: string;
}

export interface MenuTriggerProps {
  ref: (node: HTMLButtonElement | null) => void;
  onClick: (event: ReactMouseEvent<HTMLButtonElement>) => void;
  onKeyDown: (event: ReactKeyboardEvent<HTMLButtonElement>) => void;
  "aria-haspopup": "menu";
  "aria-expanded": boolean;
  type: "button";
}

export interface MenuProps {
  items: MenuItem[];
  header?: ReactNode;
  /** Accessible name of the default "…" trigger and of the open menu. */
  label?: string;
  /** Which edge the menu lines up with when there is room. */
  align?: PopoverAlign;
  /** Replace the default "…" trigger. Spread the given props onto a button. */
  renderTrigger?: (props: MenuTriggerProps) => ReactNode;
  onOpenChange?: (open: boolean) => void;
  className?: string;
}

export function Menu({
  items,
  header,
  label: givenLabel,
  align = "end",
  renderTrigger,
  onOpenChange,
  className,
}: MenuProps): ReactElement {
  const text = useMessages(messages);
  const label = givenLabel ?? text.moreActions;
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const trigger = useRef<HTMLButtonElement | null>(null);
  const surface = useRef<HTMLDivElement | null>(null);
  const itemRefs = useRef<(HTMLButtonElement | null)[]>([]);

  const position = usePopoverPosition(trigger, surface, open, {
    offset: 2,
    align,
  });

  const close = useCallback(
    (restoreFocus: boolean) => {
      setOpen(false);
      setActive(-1);
      onOpenChange?.(false);
      if (restoreFocus) trigger.current?.focus();
    },
    [onOpenChange],
  );

  function show(activeIndex: number): void {
    setOpen(true);
    setActive(activeIndex);
    onOpenChange?.(true);
  }

  useOutsideClose([trigger, surface], open, () => close(false));

  // Focus follows the active item. Without one, the menu itself takes focus
  // unless something inside it, such as a header field, already has it.
  useEffect(() => {
    if (!open) return;
    if (active >= 0) itemRefs.current[active]?.focus();
    else if (!surface.current?.contains(document.activeElement)) {
      surface.current?.focus();
    }
  }, [active, open]);

  // New items, as when a drill-down replaces them, start again from the first
  // enabled one; disabling items keeps the position. Focus moves only when it
  // was on an item that is gone or now disabled.
  const keys = JSON.stringify(items.map((item) => item.key));
  const states = items.map((item) => item.disabled === true).join();
  const shown = useRef<{ keys: string; states: string } | null>(null);
  useEffect(() => {
    if (!open) {
      shown.current = null;
      return;
    }
    const previous = shown.current;
    shown.current = { keys, states };
    if (
      previous === null ||
      (previous.keys === keys && previous.states === states)
    ) {
      return;
    }
    itemRefs.current.length = items.length;
    const focused = document.activeElement;
    if (
      focused instanceof HTMLElement &&
      surface.current?.contains(focused) === true &&
      !focused.matches(":disabled")
    ) {
      setActive(itemRefs.current.indexOf(focused as HTMLButtonElement));
      return;
    }
    const next =
      active < 0
        ? -1
        : previous.keys === keys
          ? enabledIndex(Math.min(active, items.length - 1), 1)
          : enabledIndex(0, 1);
    setActive(next);
    if (next >= 0) itemRefs.current[next]?.focus();
    else surface.current?.focus();
  }, [open, keys, states, active]);

  function enabledIndex(from: number, step: number): number {
    for (let i = 0; i < items.length; i += 1) {
      const index =
        (from + step * i + items.length * items.length) % items.length;
      if (items[index].disabled !== true) return index;
    }
    return -1;
  }

  function onTriggerKeyDown(
    event: ReactKeyboardEvent<HTMLButtonElement>,
  ): void {
    if (
      event.key === "ArrowDown" ||
      event.key === "Enter" ||
      event.key === " "
    ) {
      event.preventDefault();
      show(enabledIndex(0, 1));
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      show(enabledIndex(items.length - 1, -1));
    } else if (event.key === "Escape" && open) {
      close(true);
    }
  }

  function onTriggerClick(): void {
    if (open) close(false);
    else show(-1);
  }

  function onMenuKeyDown(event: ReactKeyboardEvent<HTMLDivElement>): void {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      close(true);
    } else if (event.key === "ArrowDown") {
      event.preventDefault();
      setActive(enabledIndex(active + 1, 1));
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      setActive(enabledIndex(active <= 0 ? items.length - 1 : active - 1, -1));
    } else if (event.key === "Home") {
      event.preventDefault();
      setActive(enabledIndex(0, 1));
    } else if (event.key === "End") {
      event.preventDefault();
      setActive(enabledIndex(items.length - 1, -1));
    } else if (event.key === "Tab") {
      close(true);
    }
  }

  const triggerProps: MenuTriggerProps = {
    ref: (node) => {
      trigger.current = node;
    },
    onClick: onTriggerClick,
    onKeyDown: onTriggerKeyDown,
    "aria-haspopup": "menu",
    "aria-expanded": open,
    type: "button",
  };

  return (
    <span className={["ds-menu", className].filter(Boolean).join(" ")}>
      {renderTrigger !== undefined ? (
        renderTrigger(triggerProps)
      ) : (
        <button
          className="ds-icon-button"
          aria-label={label}
          title={label}
          {...triggerProps}
        >
          <More />
        </button>
      )}
      {open &&
        createPortal(
          <div
            ref={surface}
            role="menu"
            aria-label={label}
            tabIndex={-1}
            className="ds-menu__surface"
            data-placement={position?.placement}
            onKeyDown={onMenuKeyDown}
            style={{
              top: position?.top ?? 0,
              left: position?.left ?? 0,
              maxHeight: position?.maxHeight,
              visibility: position === undefined ? "hidden" : undefined,
            }}
          >
            {header !== undefined && (
              <div className="ds-menu__header" role="presentation">
                {header}
              </div>
            )}
            {items.map((item, index) => (
              <button
                key={item.key}
                type="button"
                role={item.checked === undefined ? "menuitem" : "menuitemradio"}
                aria-checked={item.checked}
                lang={item.lang}
                disabled={item.disabled}
                tabIndex={index === active ? 0 : -1}
                ref={(node) => {
                  itemRefs.current[index] = node;
                }}
                className={[
                  "ds-menu__item",
                  item.danger === true && "ds-menu__item--danger",
                ]
                  .filter(Boolean)
                  .join(" ")}
                onClick={() => {
                  if (item.keepOpen !== true) close(true);
                  item.onSelect();
                }}
              >
                {item.checked !== undefined && (
                  <span
                    className="ds-menu__icon ds-menu__check"
                    aria-hidden="true"
                  >
                    {item.checked && <Check />}
                  </span>
                )}
                {item.icon !== undefined && (
                  <span className="ds-menu__icon" aria-hidden="true">
                    {item.icon}
                  </span>
                )}
                {item.label}
              </button>
            ))}
          </div>,
          trigger.current?.closest("dialog") ?? document.body,
        )}
    </span>
  );
}

const messages = defineMessages({
  en: {
    moreActions: "More actions",
  },
  fr: {
    moreActions: "Plus d'actions",
  },
});
