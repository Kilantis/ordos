import { useEffect, useState } from "react";
import {
  Navigation as NavigationList,
  NavSection,
  NavItem,
} from "../../../design-system/src/components/Navigation";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { identity } from "../api/api";
import { SectionIcon } from "./section-icon";
import type { ReactElement, ReactNode } from "react";
import { Link, useLocation } from "@tanstack/react-router";
import type { OperationId } from "../api/contract";
import { Note } from "../parts/note";
import { useAllowed } from "./permissions";
import { useApiQuery } from "./queries";

/** Names of navigation sections and destinations. */
export const destinationNames = defineMessages({
  en: {
    dashboard: "Dashboard",
    overview: "Overview",
    runs: "Runs",
    statistics: "Statistics",
    received: "Received calls",
    elements: "Elements",
    workflows: "Workflows",
    definitions: "Definitions",
    assets: "Shared assets",
    content: "Content",
    memories: "Memories",
    knowledge: "Knowledge",
    objects: "Objects",
    iam: "IAM",
    users: "Users",
    serviceAccounts: "Service accounts",
    federations: "Identity federations",
    assignments: "Role assignments",
    roles: "Roles",
    project: "Project",
    variables: "Variables",
    secrets: "Secrets",
    registries: "Registries",
    audit: "Audit",
    configuration: "Configuration",
    status: "Status",
    execution: "Execution settings",
    searchIndex: "Search index",
    modelPrices: "Model prices",
    signingKeys: "Signing keys",
  },
  fr: {
    dashboard: "Tableau de bord",
    overview: "Synthèse",
    runs: "Runs",
    statistics: "Statistiques",
    received: "Appels reçus",
    elements: "Éléments",
    workflows: "Workflows",
    definitions: "Définitions",
    assets: "Assets partagés",
    content: "Contenu",
    memories: "Mémoires",
    knowledge: "Connaissances",
    objects: "Objets",
    iam: "IAM",
    users: "Utilisateurs",
    serviceAccounts: "Comptes de service",
    federations: "Fédérations",
    assignments: "Attributions",
    roles: "Rôles",
    project: "Projet",
    variables: "Variables",
    secrets: "Secrets",
    registries: "Registres",
    audit: "Audit",
    configuration: "Configuration",
    status: "État",
    execution: "Exécution",
    searchIndex: "Indexation",
    modelPrices: "Prix des modèles",
    signingKeys: "Clés de signature",
  },
});

const messages = defineMessages({
  en: {
    navigation: "ordos navigation",
    favorites: "Favorites",
    favorite: (name: string) => `Favorite ${name}`,
    denied: "You do not have permission to view this page.",
  },
  fr: {
    navigation: "Navigation d'ordos",
    favorites: "Favoris",
    favorite: (name) => `Mettre ${name} en favori`,
    denied: "Vous n’avez pas la permission de consulter cette page.",
  },
});

type Name = keyof (typeof destinationNames)["en"];

export interface Destination {
  path: string;
  label: Name;
  group: Name;
  search?: Record<string, string>;
  // The operation the page reads: the page is offered only to callers who
  // may call it.
  operation?: OperationId;
  // Other pages of the same destination, such as its tabs.
  pages?: string[];
}

export const destinations: Destination[] = [
  { path: "/", label: "overview", group: "dashboard" },
  { path: "/runs", label: "runs", group: "dashboard", operation: "list-runs" },
  {
    path: "/statistics",
    label: "statistics",
    group: "dashboard",
    operation: "query-run-statistics",
  },
  {
    path: "/received",
    label: "received",
    group: "dashboard",
    operation: "list-trigger-calls",
  },
  {
    path: "/elements",
    label: "elements",
    group: "dashboard",
    operation: "query-elements",
  },
  {
    path: "/workflows",
    label: "definitions",
    group: "workflows",
    pages: [
      "/hook-triggers",
      "/definition-assets",
      "/definition-info",
      "/definition-variables",
      "/definition-prompts",
      "/definition-source",
    ],
  },
  {
    path: "/files",
    search: { scope: "assets" },
    label: "assets",
    group: "workflows",
    operation: "list-assets-objects",
  },
  { path: "/memories", label: "memories", group: "content" },
  { path: "/knowledge", label: "knowledge", group: "content" },
  { path: "/files", label: "objects", group: "content" },
  { path: "/iam/users", label: "users", group: "iam", operation: "list-users" },
  {
    path: "/iam/serviceAccounts",
    label: "serviceAccounts",
    group: "iam",
    operation: "list-service-accounts",
  },
  {
    path: "/iam/federations",
    label: "federations",
    group: "iam",
    operation: "list-federations",
  },
  {
    path: "/iam/assignments",
    label: "assignments",
    group: "iam",
    operation: "list-iam-bindings",
  },
  { path: "/iam/roles", label: "roles", group: "iam", operation: "list-roles" },
  {
    path: "/variables",
    label: "variables",
    group: "project",
    operation: "list-variables",
  },
  {
    path: "/credentials",
    search: { section: "secrets" },
    label: "secrets",
    group: "project",
    operation: "list-secrets",
  },
  {
    path: "/credentials",
    search: { section: "registries" },
    label: "registries",
    group: "project",
    operation: "list-registries",
  },
  {
    path: "/credentials",
    search: { section: "audit" },
    label: "audit",
    group: "project",
    operation: "list-secret-audit",
  },
  {
    path: "/administration",
    search: { section: "overview" },
    label: "status",
    group: "configuration",
  },
  {
    path: "/administration",
    search: { section: "execution" },
    label: "execution",
    group: "configuration",
  },
  {
    path: "/administration",
    search: { section: "search-index" },
    label: "searchIndex",
    group: "configuration",
  },
  {
    path: "/model-prices",
    label: "modelPrices",
    group: "configuration",
    operation: "list-models",
  },
  { path: "/signingKeys", label: "signingKeys", group: "configuration" },
];

export function selectedDestination(
  path: string,
  search: Record<string, unknown>,
) {
  return destinations.find(
    (destination) =>
      (path === destination.path ||
        !!destination.pages?.includes(path) ||
        (destination.path !== "/" &&
          path.startsWith(destination.path + "/"))) &&
      Object.entries(destination.search ?? {}).every(
        ([key, value]) =>
          String(
            search[key] ??
              (destination.path === "/credentials" ? "secrets" : "overview"),
          ) === value,
      ),
  );
}

const groups = [...new Set(destinations.map((item) => item.group))];

function destinationKey(item: Destination) {
  return item.path + JSON.stringify(item.search ?? {});
}

function readFavorites(key: string): string[] {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(key) ?? "[]");
    return Array.isArray(value)
      ? value.filter((item): item is string => typeof item === "string")
      : [];
  } catch {
    return [];
  }
}

export function Navigation({
  path,
}: {
  path: string;
  compact?: boolean;
}): ReactElement {
  const { search } = useLocation();
  const names = useMessages(destinationNames);
  const text = useMessages(messages);
  const selected = selectedDestination(path, search);
  const session = useApiQuery(["identity"], identity, () => false);
  const can = useAllowed();
  const offered = destinations.filter(
    (item) => !item.operation || can(item.operation),
  );
  const storageKey = session?.ok ? `ordos-navigation:${session.value.id}` : "";
  const [favorites, setFavorites] = useState<{ key: string; items: string[] }>({
    key: "",
    items: [],
  });
  const [expanded, setExpanded] = useState<Record<string, boolean>>({
    [selected?.group ?? "dashboard"]: true,
  });
  useEffect(() => {
    if (storageKey)
      setFavorites({ key: storageKey, items: readFavorites(storageKey) });
  }, [storageKey]);
  useEffect(() => {
    if (selected)
      setExpanded((current) => ({ ...current, [selected.group]: true }));
  }, [selected]);
  const current = favorites.key === storageKey ? favorites.items : [];
  function favorite(item: Destination, enabled: boolean) {
    const id = destinationKey(item);
    const next = enabled
      ? [...current.filter((key) => key !== id), id]
      : current.filter((key) => key !== id);
    setFavorites({ key: storageKey, items: next });
    try {
      localStorage.setItem(storageKey, JSON.stringify(next));
    } catch {
      /* Session preference still applies. */
    }
  }
  function link(item: Destination) {
    return (
      <NavItem
        key={destinationKey(item)}
        label={names[item.label]}
        selected={item === selected}
        favorite={
          storageKey ? current.includes(destinationKey(item)) : undefined
        }
        onFavoriteChange={(enabled) => favorite(item, enabled)}
        favoriteLabel={text.favorite(names[item.label])}
        render={({ href: _href, ...props }) => (
          <Link {...props} to={item.path} search={item.search} />
        )}
      />
    );
  }
  return (
    <NavigationList label={text.navigation}>
      {offered.some((item) => current.includes(destinationKey(item))) && (
        <NavSection
          label={text.favorites}
          defaultOpen
          icon={<span aria-hidden="true">☆</span>}
        >
          {offered
            .filter((item) => current.includes(destinationKey(item)))
            .map(link)}
        </NavSection>
      )}
      {groups.map((group) => (
        <NavSection
          key={group}
          label={names[group]}
          icon={<SectionIcon section={group} />}
          active={selected?.group === group}
          open={!!expanded[group]}
          onOpenChange={(open) =>
            setExpanded((previous) => ({ ...previous, [group]: open }))
          }
        >
          {offered.filter((item) => item.group === group).map(link)}
        </NavSection>
      ))}
    </NavigationList>
  );
}

/**
 * The page at a destination's own address, or a refusal when the caller may
 * not call the operation the destination reads.
 */
export function DestinationGuard({
  children,
}: {
  children: ReactNode;
}): ReactNode {
  const { pathname, search } = useLocation();
  const text = useMessages(messages);
  const can = useAllowed();
  const destination = selectedDestination(pathname, search);
  const operation =
    destination?.path === pathname ? destination.operation : undefined;
  if (operation === undefined) return children;
  const allowed = can(operation);
  if (allowed === undefined) return null;
  return allowed ? children : <Note error>{text.denied}</Note>;
}
