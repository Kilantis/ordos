import { runParent } from "./run-navigation";
import {
  Breadcrumbs as SharedBreadcrumbs,
  type BreadcrumbItem,
} from "../../../design-system/src/components/Breadcrumbs";
import { Link, useLocation } from "@tanstack/react-router";
import { run as oneRun } from "../api/api";
import { formatElement } from "../format";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { destinationNames, selectedDestination } from "./navigation";
import { usePageTrail, usePageTrailItems, useTrailReturn } from "./actions";
import { useWorkflowNames, workflowTitle } from "./workflow-names";
import { useApiQuery } from "./queries";

export function Breadcrumbs() {
  const { pathname, search } = useLocation();
  const names = useMessages(destinationNames);
  const text = useMessages(messages);
  const trail = usePageTrail();
  const given = usePageTrailItems();
  const onReturn = useTrailReturn();
  const parts = pathname.split("/").filter(Boolean);
  const section = selectedDestination(pathname, search);
  const nested =
    (section
      ? pathname !== section.path && !section.pages?.includes(pathname)
      : parts.length > 1) || trail !== null;
  const label =
    (section && names[section.label]) ??
    (pathname === "/sessions"
      ? text.sessions
      : pathname === "/administration" && search.section === "access"
        ? text.access
        : text.notFound);
  const parent =
    parts[0] === "runs" && parts.length > 1 ? runParent(search) : undefined;
  const items: BreadcrumbItem[] = [];
  if (nested)
    items.push({
      key: "section",
      label: parent?.label ?? label,
      href: parent?.to ?? section?.path ?? "/",
      onClick: onReturn,
    });
  if (parts[0] === "runs" && parts.length > 2) {
    const run = decodePathSegment(parts[1]);
    items.push({
      key: "run",
      label: <Run run={run} />,
      href: `/runs/${encodeURIComponent(run)}`,
    });
  }
  items.push({
    key: "current",
    label: (
      <span role="heading" aria-level={1}>
        {trail ??
          (pathname === "/memories/new"
            ? text.newMemory
            : pathname === "/knowledge/new"
              ? text.newKnowledge
              : nested
              ? decodePathSegment(parts.at(-1) ?? "")
              : label)}
      </span>
    ),
  });
  if (given !== null)
    return (
      <SharedBreadcrumbs
        items={given.map((item, index) => ({
          key: item.key,
          control: item.control,
          onClick: item.onClick,
          label:
            index === given.length - 1 && !item.control ? (
              <span role="heading" aria-level={1}>
                {item.label}
              </span>
            ) : (
              item.label
            ),
        }))}
        renderLink={(item, props) => (
          <button
            type="button"
            className={`${props.className} ds-breadcrumbs__button`}
            onClick={item.onClick}
          >
            {props.children}
          </button>
        )}
      />
    );
  return (
    <SharedBreadcrumbs
      items={items}
      renderLink={(item, props) => (
        <Link
          to={item.href ?? "/"}
          search={
            item.key === "section"
              ? (parent?.search ?? section?.search)
              : item.key === "run"
                ? search
                : undefined
          }
          onClick={item.onClick}
          className={props.className}
        >
          {props.children}
        </Link>
      )}
    />
  );
}

const messages = defineMessages({
  en: {
    sessions: "My sessions",
    access: "Access",
    notFound: "Page not found",
    newMemory: "New memory",
    newKnowledge: "New knowledge entry",
  },
  fr: {
    sessions: "Mes sessions",
    access: "Accès",
    notFound: "Page introuvable",
    newMemory: "Nouvelle mémoire",
    newKnowledge: "Nouvelle connaissance",
  },
});

function Run({ run }: { run: string }) {
  const answer = useApiQuery(
    ["run", run],
    () => oneRun(run),
    () => false,
  );
  const names = useWorkflowNames();
  const label =
    answer !== undefined && answer.ok
      ? `${formatElement(answer.value.element)} · ${workflowTitle(answer.value.workflow.id, names)}`
      : run;
  return <span title={run}>{label}</span>;
}

function decodePathSegment(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}
