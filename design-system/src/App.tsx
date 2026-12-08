import { useCallback, useState, type ReactElement } from "react";
import {
  AccountMenu,
  AppShell,
  Breadcrumbs,
  Navigation,
  NavItem,
  NavSection,
  SectionIcon,
  ThemeToggle,
} from "./index";
import { CatalogDemo } from "./demo/catalog";
import { RunsDemo } from "./demo/runs";
import { UsersDemo } from "./demo/users";
import { WorkflowDemo } from "./demo/workflow";

const pages = {
  catalog: { section: "Design system", label: "Catalog" },
  runs: { section: "Dashboard", label: "Runs" },
  workflow: { section: "Dashboard", label: "Workflow editor" },
  users: { section: "Configuration", label: "Users" },
} as const;

type PageKey = keyof typeof pages;

const sections: { label: string; icon: string; items: PageKey[] }[] = [
  { label: "Design system", icon: "documents", items: ["catalog"] },
  { label: "Dashboard", icon: "runs", items: ["runs", "workflow"] },
  { label: "Configuration", icon: "users", items: ["users"] },
];

/** Demonstration application. It plays the part the real applications play:
 *  it owns the routes, the navigation and the page actions, and hands them to
 *  AppShell through its slots. */
export function App(): ReactElement {
  const [page, setPage] = useState<PageKey>("catalog");
  const [favorites, setFavorites] = useState<string[]>(["runs"]);
  const [actions, setActions] = useState<ReactElement | null>(null);
  const onActions = useCallback(
    (next: ReactElement | null) => setActions(next),
    [],
  );

  return (
    <AppShell
      brand="ordos"
      version="ordos 0.3.0 · demo build"
      breadcrumbs={
        <Breadcrumbs
          items={[
            { key: "project", label: "Atlas", href: "#" },
            { key: "section", label: pages[page].section, href: "#" },
            { key: "page", label: pages[page].label },
          ]}
        />
      }
      account={
        <>
          <ThemeToggle />
          <AccountMenu
            name="nora@example.org"
            items={[
              {
                key: "profile",
                label: "My profile",
                onSelect: () => undefined,
              },
              { key: "signout", label: "Sign out", onSelect: () => undefined },
            ]}
          />
        </>
      }
      actions={actions}
      navigation={
        <Navigation>
          {sections.map((section) => (
            <NavSection
              key={section.label}
              label={section.label}
              icon={<SectionIcon name={section.icon} />}
              defaultOpen={section.items.includes(page)}
              active={section.items.includes(page)}
            >
              {section.items.map((key) => (
                <NavItem
                  key={key}
                  label={pages[key].label}
                  href={`#${key}`}
                  selected={key === page}
                  onClick={() => setPage(key)}
                  favorite={favorites.includes(key)}
                  onFavoriteChange={(on) =>
                    setFavorites((current) =>
                      on
                        ? [...current, key]
                        : current.filter((entry) => entry !== key),
                    )
                  }
                />
              ))}
            </NavSection>
          ))}
        </Navigation>
      }
    >
      {page === "catalog" && <CatalogDemo />}
      {page === "runs" && <RunsDemo onActions={onActions} />}
      {page === "users" && <UsersDemo onActions={onActions} />}
      {page === "workflow" && <WorkflowDemo onActions={onActions} />}
    </AppShell>
  );
}
