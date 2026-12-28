import { useEffect, useState } from "react";
import {
  Navigation as NavigationList,
  NavSection,
  NavItem,
} from "../../../design-system/src/components/Navigation";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { identity } from "../api/api";
import { SectionIcon } from "./section-icon";
import type { ReactElement } from "react";
import { Link, useLocation, useRouter } from "@tanstack/react-router";
import type { AnyRoute, AnyRouter } from "@tanstack/react-router";
import { pageAllowed, useAllowed } from "./permissions";
import { useApiQuery } from "./queries";

/** Names of navigation sections and destinations. */
export const destinationNames = defineMessages({
  en: {
    dashboard: "Dashboard",
    overview: "Overview",
    runs: "Runs",
    trials: "Trials",
    conversations: "Conversations",
    statistics: "Statistics",
    received: "Received calls",
    elements: "Elements",
    workflows: "Workflows",
    definitions: "Definitions",
    content: "Content",
    memories: "Memories",
    knowledge: "Knowledge",
    files: "Files",
    iam: "IAM",
    users: "Users",
    serviceAccounts: "Service accounts",
    federations: "Identity federations",
    assignments: "Role assignments",
    roles: "Roles",
    project: "Project",
    parameters: "Parameters",
    secrets: "Secrets",
    registries: "Registries",
    audit: "Audit",
    configuration: "Configuration",
    status: "Status",
    execution: "Execution settings",
    searchIndex: "Search index",
    lifecycle: "Lifecycle",
    auditSettings: "Audit settings",
    modelPrices: "Model prices",
    signingKeys: "Signing keys",
  },
  fr: {
    dashboard: "Tableau de bord",
    overview: "Synthèse",
    runs: "Runs",
    trials: "Essais",
    conversations: "Conversations",
    statistics: "Statistiques",
    received: "Appels reçus",
    elements: "Éléments",
    workflows: "Workflows",
    definitions: "Définitions",
    content: "Contenu",
    memories: "Mémoires",
    knowledge: "Connaissances",
    files: "Fichiers",
    iam: "IAM",
    users: "Utilisateurs",
    serviceAccounts: "Comptes de service",
    federations: "Fédérations",
    assignments: "Attributions",
    roles: "Rôles",
    project: "Projet",
    parameters: "Paramètres",
    secrets: "Secrets",
    registries: "Registres",
    audit: "Audit",
    configuration: "Configuration",
    status: "État",
    execution: "Exécution",
    searchIndex: "Indexation",
    lifecycle: "Cycle de vie",
    auditSettings: "Réglages de l'audit",
    modelPrices: "Prix des modèles",
    signingKeys: "Clés de signature",
  },
});

const messages = defineMessages({
  en: {
    navigation: "ordos navigation",
    favorites: "Favorites",
    favorite: (name: string) => `Favorite ${name}`,
  },
  fr: {
    navigation: "Navigation d'ordos",
    favorites: "Favoris",
    favorite: (name) => `Mettre ${name} en favori`,
  },
});

type Name = keyof (typeof destinationNames)["en"];

export interface Destination {
  path: string;
  label: Name;
  group: Name;
  search?: Record<string, string>;
  // Other pages of the same destination, such as its tabs.
  pages?: string[];
}

export const destinations: Destination[] = [
  { path: "/", label: "overview", group: "dashboard" },
  { path: "/runs", label: "runs", group: "dashboard" },
  { path: "/trials", label: "trials", group: "dashboard" },
  { path: "/conversations", label: "conversations", group: "dashboard" },
  { path: "/statistics", label: "statistics", group: "dashboard" },
  { path: "/received", label: "received", group: "dashboard" },
  { path: "/elements", label: "elements", group: "dashboard" },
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
  { path: "/memories", label: "memories", group: "content" },
  { path: "/knowledge", label: "knowledge", group: "content" },
  { path: "/files", label: "files", group: "content" },
  { path: "/iam/users", label: "users", group: "iam" },
  { path: "/iam/serviceAccounts", label: "serviceAccounts", group: "iam" },
  { path: "/iam/federations", label: "federations", group: "iam" },
  { path: "/iam/assignments", label: "assignments", group: "iam" },
  { path: "/iam/roles", label: "roles", group: "iam" },
  { path: "/parameters", label: "parameters", group: "project" },
  {
    path: "/credentials",
    search: { section: "secrets" },
    label: "secrets",
    group: "project",
  },
  {
    path: "/credentials",
    search: { section: "registries" },
    label: "registries",
    group: "project",
  },
  { path: "/audit", label: "audit", group: "project" },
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
    path: "/administration",
    search: { section: "lifecycle" },
    label: "lifecycle",
    group: "configuration",
  },
  {
    path: "/administration",
    search: { section: "audit" },
    label: "auditSettings",
    group: "configuration",
  },
  { path: "/model-prices", label: "modelPrices", group: "configuration" },
  { path: "/signingKeys", label: "signingKeys", group: "configuration" },
];

export function selectedDestination(
  path: string,
  search: Record<string, unknown>,
) {
  // A trial opened from the list of trials belongs to it.
  if (path.startsWith("/runs/") && String(search.from).startsWith("/trials"))
    path = "/trials";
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
  const router = useRouter();
  // A destination is offered when the page it opens may open.
  const offered = destinations.filter(
    (item) =>
      pageAllowed(
        can,
        routeAt(router, item.path)?.options.staticData?.access,
        item.search ?? {},
      ) === true,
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
      {groups
        .filter((group) => offered.some((item) => item.group === group))
        .map((group) => (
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

function routeAt(router: AnyRouter, path: string): AnyRoute | undefined {
  return (router.routesByPath as Record<string, AnyRoute | undefined>)[path];
}
