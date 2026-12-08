import type { InputHTMLAttributes, ReactElement, ReactNode, Ref } from "react";
import { defineMessages, useMessages } from "../i18n";
import { isComposing } from "./composition";

export interface SearchFieldProps extends Omit<
  InputHTMLAttributes<HTMLInputElement>,
  "type" | "value" | "onChange" | "onSubmit"
> {
  value: string;
  onValueChange: (value: string) => void;
  /** Accessible name. Defaults to "Search". */
  label?: string;
  /** Submitted on Enter, for applications that do not search on every keystroke. */
  onSubmit?: (value: string) => void;
  /** Controls attached to the right of the field, such as a filter menu. */
  trailing?: ReactNode;
  tags?: ReactNode;
  inputRef?: Ref<HTMLInputElement>;
}

export function SearchField({
  value,
  onValueChange,
  label: givenLabel,
  onSubmit,
  onKeyDown,
  trailing,
  tags,
  inputRef,
  className,
  placeholder,
  ...rest
}: SearchFieldProps): ReactElement {
  const text = useMessages(messages);
  const label = givenLabel ?? text.search;
  return (
    <div className={["ds-search", className].filter(Boolean).join(" ")}>
      {tags}
      <input
        ref={inputRef}
        type="search"
        aria-label={label}
        placeholder={placeholder ?? label}
        value={value}
        onChange={(event) => onValueChange(event.target.value)}
        onKeyDown={(event) => {
          onKeyDown?.(event);
          if (
            !event.defaultPrevented &&
            !isComposing(event) &&
            event.key === "Enter" &&
            onSubmit !== undefined
          ) {
            event.preventDefault();
            onSubmit(value);
          }
        }}
        {...rest}
      />
      {trailing !== undefined && (
        <span className="ds-search__trailing">{trailing}</span>
      )}
    </div>
  );
}

const messages = defineMessages({
  en: {
    search: "Search",
  },
  fr: {
    search: "Rechercher",
  },
});
