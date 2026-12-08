import {
  useEffect,
  useRef,
  useState,
  type ReactElement,
  type ReactNode,
} from "react";
import { defineMessages, useMessages } from "../i18n";
import { PreviewSlotContext } from "./PreviewSlot";
import { IconButton } from "./IconButton";
import { ChevronLeft, ChevronRight, Close, Menu as MenuIcon } from "./icons";
import { NavigationProvider } from "./Navigation";
import { useFocusTrap, useMediaQuery, useOutsideClose } from "./popover-hooks";

export interface AppShellLabels {
  openNavigation: string;
  closeNavigation: string;
  collapseNavigation: string;
  expandNavigation: string;
  navigation: string;
}

const messages = defineMessages({
  en: {
    openNavigation: "Open navigation",
    closeNavigation: "Close navigation",
    collapseNavigation: "Collapse navigation",
    expandNavigation: "Expand navigation",
    navigation: "Navigation",
  },
  fr: {
    openNavigation: "Ouvrir la navigation",
    closeNavigation: "Fermer la navigation",
    collapseNavigation: "Réduire la navigation",
    expandNavigation: "Développer la navigation",
    navigation: "Navigation",
  },
});

export interface AppShellProps {
  /** Navigation owned by the application: its own sections, routes and links.
   *  Use `renderNavigation` instead when the compact rail needs different
   *  markup; both receive the shared navigation context either way. */
  navigation?: ReactNode;
  renderNavigation?: (compact: boolean) => ReactNode;
  /** Project identity and the path to the current page live here, not in the
   *  sidebar. */
  breadcrumbs?: ReactNode;
  /** Account, theme and anything else that belongs at the top right. */
  account?: ReactNode;
  /** Page actions, replaced in place by selection actions. */
  actions?: ReactNode;
  /** Small application mark at the top of the sidebar. Optional. */
  brand?: ReactNode;
  /** Build information below the content. */
  version?: string;
  children: ReactNode;
  defaultCollapsed?: boolean;
  collapsed?: boolean;
  onCollapsedChange?: (collapsed: boolean) => void;
  labels?: Partial<AppShellLabels>;
}

export function AppShell({
  navigation,
  renderNavigation,
  breadcrumbs,
  account,
  actions,
  brand,
  version,
  children,
  defaultCollapsed = false,
  collapsed,
  onCollapsedChange,
  labels,
}: AppShellProps): ReactElement {
  const text = { ...useMessages(messages), ...labels };
  const mobile = useMediaQuery("(max-width: 640px)");
  const [internalCollapsed, setInternalCollapsed] = useState(defaultCollapsed);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const drawer = useRef<HTMLDivElement | null>(null);
  const [body, setBody] = useState<HTMLDivElement | null>(null);
  const [previewMount, setPreviewMount] = useState<HTMLDivElement | null>(null);
  const isCollapsed = (collapsed ?? internalCollapsed) && !mobile;

  useEffect(() => {
    if (!mobile) setDrawerOpen(false);
  }, [mobile]);

  useEffect(() => {
    if (!drawerOpen) return;
    function onKeyDown(event: KeyboardEvent): void {
      if (event.key === "Escape") setDrawerOpen(false);
    }
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [drawerOpen]);

  useOutsideClose([drawer], drawerOpen, () => setDrawerOpen(false));
  useFocusTrap(drawer, drawerOpen);

  function toggleCollapsed(): void {
    const next = !isCollapsed;
    setInternalCollapsed(next);
    onCollapsedChange?.(next);
  }

  const compact = isCollapsed && !mobile;
  const navigationContent = renderNavigation?.(compact) ?? navigation;

  const sidebarBody = (
    <NavigationProvider
      value={{
        compact,
        onNavigate: mobile ? () => setDrawerOpen(false) : undefined,
      }}
    >
      {!mobile && (
        <div className="ds-app__brand">
          {!compact && <span className="ds-app__logo">{brand}</span>}
          <IconButton
            label={
              isCollapsed ? text.expandNavigation : text.collapseNavigation
            }
            aria-expanded={!isCollapsed}
            onClick={toggleCollapsed}
          >
            {isCollapsed ? <ChevronRight /> : <ChevronLeft />}
          </IconButton>
        </div>
      )}
      <div className="ds-app__navigation">{navigationContent}</div>
    </NavigationProvider>
  );

  return (
    <div
      className="ds-app"
      data-collapsed={compact || undefined}
      data-mobile={mobile || undefined}
    >
      {!mobile && (
        <aside className="ds-app__sidebar" aria-label={text.navigation}>
          {sidebarBody}
        </aside>
      )}

      {mobile && drawerOpen && (
        <div className="ds-app__scrim">
          <div
            ref={drawer}
            className="ds-app__drawer"
            role="dialog"
            tabIndex={-1}
            aria-modal="true"
            aria-label={text.navigation}
          >
            <div className="ds-app__drawer-head">
              <IconButton
                label={text.closeNavigation}
                onClick={() => setDrawerOpen(false)}
              >
                <Close />
              </IconButton>
            </div>
            {sidebarBody}
          </div>
        </div>
      )}

      <div
        className="ds-app__main"
        inert={mobile && drawerOpen ? true : undefined}
      >
        <header className="ds-app__topbar">
          {mobile && (
            <IconButton
              label={text.openNavigation}
              aria-expanded={drawerOpen}
              onClick={() => setDrawerOpen(true)}
            >
              <MenuIcon />
            </IconButton>
          )}
          <div className="ds-app__breadcrumbs">{breadcrumbs}</div>
          <div className="ds-app__account">{account}</div>
        </header>
        <PreviewSlotContext.Provider value={{ body, mount: previewMount }}>
          <div className="ds-app__body" ref={setBody}>
            <div className="ds-app__page">
              <div className="ds-app__actions">{actions}</div>
              <main className="ds-app__content">{children}</main>
            </div>
            <div className="ds-app__preview-slot" ref={setPreviewMount} />
          </div>
        </PreviewSlotContext.Provider>
        {version !== undefined && (
          <footer className="ds-app__footer">
            <p className="ds-app__version">{version}</p>
          </footer>
        )}
      </div>
    </div>
  );
}
