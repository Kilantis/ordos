import {
  useEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactElement,
} from "react";
import { createPortal } from "react-dom";
import { defineMessages, useMessages } from "../i18n";
import { Check, ChevronDown } from "./icons";
import { useOutsideClose, usePopoverPosition } from "./popover-hooks";

export interface PickerOption<Value extends string = string> {
  value: Value;
  label: string;
  description?: string;
  disabled?: boolean;
  /** Consecutive options naming the same group are listed under its heading. */
  group?: string;
}

export interface PickerProps<Value extends string = string> {
  id: string;
  value: Value | null;
  onValueChange: (value: Value) => void;
  options: PickerOption<Value>[];
  placeholder?: string;
  disabled?: boolean;
  /** Submitted with the surrounding form when set. */
  name?: string;
  "aria-describedby"?: string;
  "aria-invalid"?: boolean;
  "aria-label"?: string;
  required?: boolean;
  className?: string;
}

export function Picker<Value extends string = string>({
  id,
  value,
  onValueChange,
  options,
  placeholder,
  disabled = false,
  name,
  className,
  required,
  ...aria
}: PickerProps<Value>): ReactElement {
  const text = useMessages(messages);
  const [open, setOpen] = useState(false);
  const selectedIndex = options.findIndex((option) => option.value === value);
  // Options may be reordered while the user is choosing a value.
  const [activeValue, setActiveValue] = useState<Value | null>(value);
  const active = options.findIndex((option) => option.value === activeValue);
  function setActive(index: number): void {
    setActiveValue(options[index]?.value ?? null);
  }
  const field = useRef<HTMLButtonElement | null>(null);
  const list = useRef<HTMLUListElement | null>(null);
  const typed = useRef({ text: "", at: 0 });

  useEffect(() => {
    if (open && field.current?.matches(":disabled")) setOpen(false);
  });

  const position = usePopoverPosition(field, list, open, {
    offset: 4,
    align: "start",
    matchWidth: true,
  });

  useEffect(() => {
    if (!open) return;
    const option = list.current?.querySelector<HTMLElement>(
      '[data-active="true"]',
    );
    option?.scrollIntoView({ block: "nearest" });
  }, [active, open]);

  useOutsideClose([field, list], open, () => setOpen(false));

  function show(from: number): void {
    if (field.current?.matches(":disabled")) return;
    setOpen(true);
    setActive(from >= 0 ? from : nextEnabled(0, 1));
  }

  function nextEnabled(from: number, step: number): number {
    for (let i = 0; i < options.length; i += 1) {
      const index =
        (from + step * i + options.length * options.length) % options.length;
      if (options[index].disabled !== true) return index;
    }
    return -1;
  }

  function choose(index: number): void {
    // The popup can sit outside a disabled fieldset that contains its trigger.
    if (field.current?.matches(":disabled")) {
      setOpen(false);
      return;
    }
    const option = options[index];
    if (option === undefined || option.disabled === true) return;
    onValueChange(option.value);
    setOpen(false);
    field.current?.focus();
  }

  function onKeyDown(event: ReactKeyboardEvent<HTMLButtonElement>): void {
    if (event.key === "Escape") {
      if (!open) return;
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
      return;
    }
    if (event.key === "Tab") {
      setOpen(false);
      return;
    }
    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      if (open) choose(active);
      else show(selectedIndex);
      return;
    }
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const step = event.key === "ArrowDown" ? 1 : -1;
      if (!open) {
        show(selectedIndex >= 0 ? selectedIndex : nextEnabled(0, step));
        return;
      }
      setActive(nextEnabled(active + step, step));
      return;
    }
    if (event.key === "Home" || event.key === "End") {
      event.preventDefault();
      if (!open) show(-1);
      setActive(
        event.key === "Home"
          ? nextEnabled(0, 1)
          : nextEnabled(options.length - 1, -1),
      );
      return;
    }
    if (
      event.key.length === 1 &&
      !event.metaKey &&
      !event.ctrlKey &&
      !event.altKey
    ) {
      // Type-ahead: jump to the option whose label starts with what was typed.
      const now = Date.now();
      typed.current = {
        text:
          now - typed.current.at > 700
            ? event.key
            : typed.current.text + event.key,
        at: now,
      };
      const prefix = typed.current.text.toLowerCase();
      const index = options.findIndex(
        (option) =>
          option.disabled !== true &&
          option.label.toLowerCase().startsWith(prefix),
      );
      if (index >= 0) {
        if (!open) show(index);
        else setActive(index);
      }
    }
  }

  const selected = selectedIndex >= 0 ? options[selectedIndex] : undefined;
  const listId = `${id}-list`;

  return (
    <div className={["ds-picker", className].filter(Boolean).join(" ")}>
      <button
        ref={field}
        id={id}
        type="button"
        role="combobox"
        className="ds-picker__field"
        disabled={disabled}
        aria-controls={listId}
        aria-expanded={open}
        aria-activedescendant={
          open && active >= 0 ? `${id}-option-${active}` : undefined
        }
        aria-required={required}
        onKeyDown={onKeyDown}
        onClick={() => (open ? setOpen(false) : show(selectedIndex))}
        {...aria}
      >
        <span
          className={
            selected === undefined
              ? "ds-picker__placeholder"
              : "ds-picker__value"
          }
        >
          {selected?.label ?? placeholder ?? text.select}
        </span>
        <ChevronDown className="ds-picker__arrow" />
      </button>
      {name !== undefined && (
        <input type="hidden" name={name} value={value ?? ""} disabled={disabled} />
      )}
      {open &&
        createPortal(
          <ul
            ref={list}
            id={listId}
            role="listbox"
            aria-labelledby={id}
            className="ds-picker__list"
            style={{
              top: position?.top ?? 0,
              left: position?.left ?? 0,
              width: position?.width,
              maxHeight: position?.maxHeight,
              visibility: position === undefined ? "hidden" : undefined,
            }}
          >
            {groupRuns(options).map((run) => {
              const items = run.indexes.map((index) => {
                const option = options[index];
                return (
                  <li
                    key={option.value}
                    id={`${id}-option-${index}`}
                    role="option"
                    aria-selected={option.value === value}
                    aria-disabled={option.disabled}
                    data-active={index === active || undefined}
                    className="ds-picker__option"
                    onPointerDown={(event) => event.preventDefault()}
                    onClick={() => choose(index)}
                    onPointerEnter={() => setActive(index)}
                  >
                    <span className="ds-picker__check" aria-hidden="true">
                      {option.value === value && <Check />}
                    </span>
                    <span>
                      {option.label}
                      {option.description !== undefined && (
                        <span className="ds-picker__description">
                          {option.description}
                        </span>
                      )}
                    </span>
                  </li>
                );
              });
              if (run.group === undefined) return items;
              const heading = `${id}-group-${run.indexes[0]}`;
              return (
                <li
                  key={heading}
                  role="group"
                  aria-labelledby={heading}
                  className="ds-picker__group"
                >
                  <span id={heading} className="ds-picker__group-label">
                    {run.group}
                  </span>
                  <ul role="none">{items}</ul>
                </li>
              );
            })}
          </ul>,
          field.current?.closest("dialog") ?? document.body,
        )}
    </div>
  );
}

// Split the options into runs of consecutive options with the same group.
function groupRuns(
  options: PickerOption<string>[],
): { group?: string; indexes: number[] }[] {
  const runs: { group?: string; indexes: number[] }[] = [];
  options.forEach((option, index) => {
    const last = runs[runs.length - 1];
    if (last !== undefined && last.group === option.group)
      last.indexes.push(index);
    else runs.push({ group: option.group, indexes: [index] });
  });
  return runs;
}

const messages = defineMessages({
  en: {
    select: "Select…",
  },
  fr: {
    select: "Sélectionner…",
  },
});
