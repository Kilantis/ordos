import { useState } from "react";
import { AccountMenu } from "./AccountMenu";
import { AppShell } from "./AppShell";
import { Breadcrumbs } from "./Breadcrumbs";
import { Button } from "./Button";
import { EmptyState, ErrorState, LoadingState, Notice } from "./states";
import { NavItem, NavSection, Navigation } from "./Navigation";
import { SectionIcon } from "./SectionIcon";
import { SelectionActions } from "./SelectionActions";
import { ThemeToggle } from "./ThemeToggle";

export const Shell = () => {
  const [selected, setSelected] = useState(0);
  return (
    <div style={{ height: "80vh", border: "1px solid var(--sienna-line)" }}>
      <AppShell
        brand="ordos"
        version="ordos 0.3.0"
        breadcrumbs={
          <Breadcrumbs
            items={[
              { key: "p", label: "Atlas", href: "#" },
              { key: "s", label: "Users", href: "#" },
              { key: "c", label: "Nora Moreau" },
            ]}
          />
        }
        account={
          <>
            <ThemeToggle />
            <AccountMenu
              name="nora@example.org"
              items={[
                { key: "out", label: "Sign out", onSelect: () => undefined },
              ]}
            />
          </>
        }
        navigation={
          <Navigation>
            <NavSection
              label="Dashboard"
              icon={<SectionIcon name="dashboard" />}
              defaultOpen
              active
            >
              <NavItem
                label="Runs"
                href="#runs"
                selected
                favorite
                onFavoriteChange={() => undefined}
              />
              <NavItem
                label="Hooks"
                href="#hooks"
                favorite={false}
                onFavoriteChange={() => undefined}
              />
            </NavSection>
            <NavSection
              label="Configuration"
              icon={<SectionIcon name="settings" />}
            >
              <NavItem label="Users" href="#users" />
            </NavSection>
          </Navigation>
        }
        actions={
          selected > 0 ? (
            <SelectionActions count={selected} onClear={() => setSelected(0)}>
              <Button onClick={() => undefined}>Suspend</Button>
            </SelectionActions>
          ) : (
            <Button variant="quiet" onClick={() => setSelected(3)}>
              Select three rows
            </Button>
          )
        }
      >
        <div style={{ padding: 16 }}>
          <p>
            The action bar keeps its height whether or not a selection is
            active.
          </p>
        </div>
      </AppShell>
    </div>
  );
};

export const CollectionStates = () => (
  <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
    <LoadingState />
    <LoadingState variant="refresh" label="Refreshing…" />
    <EmptyState
      title="No runs yet"
      description="Runs appear here once a workflow starts."
    />
    <EmptyState
      title="No matching runs"
      description="No run matches the current filters."
    />
    <ErrorState
      title="The list could not be loaded"
      description="The server did not answer."
      onRetry={() => undefined}
    />
    <Notice tone="warning" title="Insufficient permission">
      Ask an administrator for access to this collection.
    </Notice>
  </div>
);
