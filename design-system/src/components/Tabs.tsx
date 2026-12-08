import {
  useId,
  useRef,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactElement,
  type ReactNode,
} from "react";

export interface Tab {
  key: string;
  label: string;
  /** A short marker such as a step count; not a navigation counter. */
  badge?: ReactNode;
}

/** The ID of the tab for `key`, for a panel rendered outside Tabs. */
export function tabId(tabsId: string, key: string): string {
  return `${tabsId}-tab-${key}`;
}

export interface TabsProps {
  /** Stable ID prefix when the application renders the panel separately;
   *  label that panel with `tabId(id, active)`. */
  id?: string;
  /** ID of the active panel rendered outside this component. */
  panelId?: string;
  tabs: Tab[];
  active: string;
  onChange: (key: string) => void;
  label: string;
  children?: ReactNode;
}

export function Tabs({
  id: suppliedId,
  panelId,
  tabs,
  active,
  onChange,
  label,
  children,
}: TabsProps): ReactElement {
  const list = useRef<HTMLDivElement>(null);
  const generatedId = useId();
  const id = suppliedId ?? generatedId;

  function onKeyDown(event: ReactKeyboardEvent<HTMLDivElement>): void {
    const index = tabs.findIndex((tab) => tab.key === active);
    let next = index;
    if (event.key === "ArrowRight") next = (index + 1) % tabs.length;
    else if (event.key === "ArrowLeft")
      next = (index - 1 + tabs.length) % tabs.length;
    else if (event.key === "Home") next = 0;
    else if (event.key === "End") next = tabs.length - 1;
    else return;
    event.preventDefault();
    onChange(tabs[next].key);
    list.current?.querySelectorAll<HTMLElement>('[role="tab"]')[next]?.focus();
  }

  return (
    <div className="ds-tabs">
      <div
        ref={list}
        role="tablist"
        aria-label={label}
        className="ds-tabs__list"
        onKeyDown={onKeyDown}
      >
        {tabs.map((tab) => (
          <button
            key={tab.key}
            type="button"
            role="tab"
            id={tabId(id, tab.key)}
            aria-selected={tab.key === active}
            aria-controls={tab.key === active ? (children !== undefined ? `${id}-panel` : panelId) : undefined}
            tabIndex={tab.key === active ? 0 : -1}
            className="ds-tabs__tab"
            onClick={() => onChange(tab.key)}
          >
            {tab.label}
            {tab.badge !== undefined && (
              <span className="ds-tabs__badge">{tab.badge}</span>
            )}
          </button>
        ))}
      </div>
      {children !== undefined && (
        <div
          role="tabpanel"
          id={`${id}-panel`}
          aria-labelledby={tabId(id, active)}
          tabIndex={0}
          className="ds-tabs__panel"
        >
          {children}
        </div>
      )}
    </div>
  );
}
