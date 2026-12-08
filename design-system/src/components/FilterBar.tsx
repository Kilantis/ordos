import { useState, type ReactElement, type ReactNode } from "react";
import { defineMessages, useMessages } from "../i18n";
import { IconButton } from "./IconButton";
import { Menu, type MenuItem } from "./Menu";
import { Close, Filter } from "./icons";

export interface FilterBarProps {
  /** Usually a SearchField. */
  search?: ReactNode;
  /** Filter menu, display menu and anything else attached to the band. */
  controls?: ReactNode;
  /** Active constraints, rendered as removable chips. */
  chips?: ReactNode;
  children?: ReactNode;
}

export function FilterBar({
  search,
  controls,
  chips,
  children,
}: FilterBarProps): ReactElement {
  return (
    <div className="ds-filter-bar">
      <div className="ds-filter-bar__row">
        {search}
        {controls !== undefined && (
          <div className="ds-filter-bar__controls">{controls}</div>
        )}
      </div>
      {children}
      {chips !== undefined && (
        <div className="ds-filter-bar__chips">{chips}</div>
      )}
    </div>
  );
}

export interface FilterChipProps {
  label: string;
  value?: string;
  onRemove: () => void;
  removeLabel?: string;
}

export function FilterChip({
  label,
  value,
  onRemove,
  removeLabel,
}: FilterChipProps): ReactElement {
  const text = useMessages(messages);
  const name = value === undefined ? label : text.named(label, value);
  return (
    <span className="ds-filter-chip">
      <span className="ds-filter-chip__label">{name}</span>
      <IconButton
        label={removeLabel ?? text.remove(name)}
        className="ds-filter-chip__remove"
        onClick={onRemove}
      >
        <Close size={12} />
      </IconButton>
    </span>
  );
}

export interface FilterFieldOption {
  value: string;
  label: string;
}

export interface FilterField {
  /** Query parameter the application sends to the server. */
  field: string;
  label: string;
  options: FilterFieldOption[];
}

export interface FilterConstraint {
  field: string;
  value: string;
  fieldLabel: string;
  valueLabel: string;
}

export interface FilterMenuProps {
  /** Only list fields the collection endpoint can actually filter on. */
  fields: FilterField[];
  onAdd: (constraint: FilterConstraint) => void;
  label?: string;
  backLabel?: string;
}

export function FilterMenu({
  fields,
  onAdd,
  label: givenLabel,
  backLabel,
}: FilterMenuProps): ReactElement {
  const text = useMessages(messages);
  const label = givenLabel ?? text.filter;
  const [field, setField] = useState<FilterField>();

  const items: MenuItem[] =
    field === undefined
      ? fields.map((candidate) => ({
          key: `field:${candidate.field}`,
          label: candidate.label,
          keepOpen: true,
          onSelect: () => setField(candidate),
        }))
      : [
          {
            key: "back",
            label: `← ${backLabel ?? text.allProperties}`,
            keepOpen: true,
            onSelect: () => setField(undefined),
          },
          ...field.options.map((option) => ({
            key: `value:${option.value}`,
            label: option.label,
            onSelect: () =>
              onAdd({
                field: field.field,
                value: option.value,
                fieldLabel: field.label,
                valueLabel: option.label,
              }),
          })),
        ];

  return (
    <Menu
      items={items}
      label={field === undefined ? label : field.label}
      onOpenChange={(open) => {
        if (!open) setField(undefined);
      }}
      renderTrigger={(props) => (
        <button
          className="ds-icon-button"
          aria-label={label}
          title={label}
          {...props}
        >
          <Filter />
        </button>
      )}
    />
  );
}

const messages = defineMessages({
  en: {
    named: (label: string, value: string) => `${label}: ${value}`,
    remove: (name: string) => `Remove ${name}`,
    filter: "Filter",
    allProperties: "All properties",
  },
  fr: {
    named: (label, value) => `${label} : ${value}`,
    remove: (name) => `Retirer ${name}`,
    filter: "Filtrer",
    allProperties: "Toutes les propriétés",
  },
});
