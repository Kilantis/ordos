import {
  createContext,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type ReactElement,
  type ReactNode,
} from "react";
import { defineMessages, useMessages } from "../i18n";
import { ChevronDown, ChevronRight, Star } from "./icons";
import { useOutsideClose } from "./popover-hooks";

interface NavigationState {
  /** True while the desktop rail is collapsed to icons. */
  compact: boolean;
  /** Closes the mobile off-canvas menu after a navigation. */
  onNavigate?: () => void;
}

const NavigationContext = createContext<NavigationState>({ compact: false });

export const NavigationProvider = NavigationContext.Provider;

export function useNavigationState(): NavigationState {
  return useContext(NavigationContext);
}

export interface NavigationProps {
  children: ReactNode;
  label?: string;
}

export function Navigation({
  children,
  label,
}: NavigationProps): ReactElement {
  const text = useMessages(messages);
  const { compact } = useNavigationState();
  return (
    <nav
      className="ds-navigation"
      data-compact={compact || undefined}
      aria-label={label ?? text.main}
    >
      {children}
    </nav>
  );
}

export interface NavSectionProps {
  label: string;
  icon?: ReactNode;
  children: ReactNode;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** Marks the section that contains the current page. */
  active?: boolean;
}

export function NavSection({
  label,
  icon,
  children,
  defaultOpen = false,
  open,
  onOpenChange,
  active = false,
}: NavSectionProps): ReactElement {
  const { compact, onNavigate } = useNavigationState();
  const [internalOpen, setInternalOpen] = useState(defaultOpen);
  const [flyout, setFlyout] = useState(false);
  const section = useRef<HTMLDivElement | null>(null);
  const trigger = useRef<HTMLButtonElement | null>(null);
  const id = useId();
  const expanded = open ?? internalOpen;

  useEffect(() => {
    if (!compact) setFlyout(false);
  }, [compact]);

  useOutsideClose([section], flyout, () => setFlyout(false));

  function toggle(): void {
    const next = !expanded;
    setInternalOpen(next);
    onOpenChange?.(next);
  }

  if (compact) {
    return (
      <div
        ref={section}
        className="ds-nav-section ds-nav-section--compact"
        onPointerEnter={() => setFlyout(true)}
        onPointerLeave={() => setFlyout(false)}
        onFocus={() => setFlyout(true)}
        onBlur={(event) => {
          if (!event.currentTarget.contains(event.relatedTarget))
            setFlyout(false);
        }}
        onKeyDown={(event) => {
          if (event.key === "Escape" && flyout) {
            event.preventDefault();
            event.stopPropagation();
            trigger.current?.focus();
            setFlyout(false);
          }
        }}
      >
        <button
          ref={trigger}
          type="button"
          className="ds-nav-section__rail"
          aria-label={label}
          title={label}
          aria-expanded={flyout}
          data-active={active || undefined}
          onClick={() => setFlyout(true)}
        >
          {icon}
        </button>
        {flyout && (
          <div
            className="ds-nav-section__flyout"
            role="group"
            aria-label={label}
          >
            <p className="ds-nav-section__flyout-title">{label}</p>
            <NavigationProvider
              value={{
                compact,
                onNavigate: () => {
                  setFlyout(false);
                  onNavigate?.();
                },
              }}
            >
              <ul>{children}</ul>
            </NavigationProvider>
          </div>
        )}
      </div>
    );
  }

  return (
    <div className="ds-nav-section">
      <h2>
        <button
          type="button"
          className="ds-nav-section__toggle"
          aria-expanded={expanded}
          aria-controls={id}
          data-active={active || undefined}
          onClick={toggle}
        >
          {icon !== undefined && (
            <span className="ds-nav-section__icon" aria-hidden="true">
              {icon}
            </span>
          )}
          <span className="ds-nav-section__label">{label}</span>
          <span className="ds-nav-section__chevron" aria-hidden="true">
            {expanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
          </span>
        </button>
      </h2>
      <ul id={id} hidden={!expanded}>
        {children}
      </ul>
    </div>
  );
}

export interface NavItemLinkProps {
  href?: string;
  className: string;
  "aria-current": "page" | undefined;
  onClick: () => void;
  children: ReactNode;
}

export interface NavItemProps {
  label: ReactNode;
  href?: string;
  onClick?: () => void;
  selected?: boolean;
  icon?: ReactNode;
  /** Render with the application's router link component. */
  render?: (props: NavItemLinkProps) => ReactNode;
  /** Favourites are a local preference the application stores per app and
   *  account; this only draws the star and reports the change. */
  favorite?: boolean;
  onFavoriteChange?: (favorite: boolean) => void;
  favoriteLabel?: string;
}

export function NavItem({
  label,
  href,
  onClick,
  selected = false,
  icon,
  render,
  favorite,
  onFavoriteChange,
  favoriteLabel: givenFavoriteLabel,
}: NavItemProps): ReactElement {
  const text = useMessages(messages);
  const favoriteLabel = givenFavoriteLabel ?? text.favorite;
  const { onNavigate } = useNavigationState();
  const props: NavItemLinkProps = {
    href,
    className: "ds-nav-item__link",
    "aria-current": selected ? "page" : undefined,
    onClick: () => {
      onClick?.();
      onNavigate?.();
    },
    children: (
      <>
        {icon !== undefined && (
          <span className="ds-nav-item__icon" aria-hidden="true">
            {icon}
          </span>
        )}
        {label}
      </>
    ),
  };

  return (
    <li className="ds-nav-item" data-selected={selected || undefined}>
      {render !== undefined ? (
        render(props)
      ) : (
        <a
          href={href}
          className={props.className}
          aria-current={props["aria-current"]}
          onClick={props.onClick}
        >
          {props.children}
        </a>
      )}
      {favorite !== undefined && onFavoriteChange !== undefined && (
        <button
          type="button"
          className="ds-nav-item__favorite"
          data-on={favorite || undefined}
          aria-pressed={favorite}
          aria-label={favoriteLabel}
          title={favoriteLabel}
          onClick={() => onFavoriteChange(!favorite)}
        >
          <Star size={14} filled={favorite} />
        </button>
      )}
    </li>
  );
}

const messages = defineMessages({
  en: {
    main: "Main",
    favorite: "Favourite",
  },
  fr: {
    main: "Principale",
    favorite: "Favori",
  },
});
