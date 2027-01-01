import type { ReactNode } from "react";
import { fromInteractiveElement } from "../../../design-system/src/components/selection";
import { Menu } from "../../../design-system/src/components/Menu";
import type { MenuItem } from "../../../design-system/src/components/Menu";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";

// Shared list and search row for knowledge entries and memories.
export function EntryCard({
  titleLink,
  subtitle,
  state,
  meta,
  actions,
  actionsLabel,
  onOpen,
  children,
}: {
  titleLink: ReactNode;
  subtitle?: string;
  state?: string;
  meta: ReactNode[];
  actions?: MenuItem[];
  actionsLabel?: string;
  onOpen?: () => void;
  children?: ReactNode;
}) {
  const text = useMessages(messages);
  return (
    <article
      className={onOpen ? "entry entry--clickable" : "entry"}
      onClick={
        onOpen
          ? (event) => {
              if (
                !event.currentTarget.contains(event.target as Node) ||
                fromInteractiveElement(event.target) ||
                window.getSelection()?.isCollapsed === false
              )
                return;
              onOpen();
            }
          : undefined
      }
    >
      <div className="entry__h">
        {titleLink}
        {state && state !== "active" && (
          <span className={`entry__st entry__st--${state}`}>
            {stateLabel(state)}
          </span>
        )}
        {actions && actions.length > 0 && (
          <Menu label={actionsLabel ?? text.actions} items={actions} />
        )}
      </div>
      {subtitle && <p className="entry__k">{subtitle}</p>}
      <p className="entry__m">
        {meta.map((item, at) => (
          <span key={at}>{item}</span>
        ))}
      </p>
      {children}
    </article>
  );
}

// Flatten common Markdown formatting and truncate near a word boundary when possible.
const previewChars = 800;
export function previewText(content: string, limit = previewChars): string {
  const flat = content
    .replace(/^---\n[\s\S]*?\n---\n/, "")
    .split("\n")
    .map((line) => line.replace(/^\s*(#{1,6}|[-*+>]|\d+\.)\s+/, ""))
    .join(" ")
    .replace(/!?\[([^\]]*)\]\([^\s)]*\)/g, "$1")
    .replace(/[`*]/g, "")
    .replace(/\s+/g, " ")
    .trim();
  if (flat.length <= limit) return flat;
  const cut = flat.slice(0, limit);
  const space = cut.lastIndexOf(" ");
  return `${(space > limit / 2 ? cut.slice(0, space) : cut).trimEnd()}…`;
}

export function stateLabel(state: string): string {
  const names = stateNames[currentLanguage()];
  return Object.hasOwn(names, state)
    ? names[state as keyof (typeof stateNames)["en"]]
    : state;
}

export function indexStateLabel(state: string): string {
  // An entry out of the index reports its own state.
  const names = indexStateNames[currentLanguage()];
  return Object.hasOwn(names, state)
    ? names[state as keyof (typeof indexStateNames)["en"]]
    : stateLabel(state);
}

const messages = defineMessages({
  en: { actions: "Actions" },
  fr: { actions: "Actions" },
});

const stateNames = defineMessages({
  en: {
    active: "active",
    excluded: "excluded",
    hidden: "hidden",
    deleted: "deleted",
  },
  fr: {
    active: "active",
    excluded: "exclue",
    hidden: "masquée",
    deleted: "supprimée",
  },
});

const indexStateNames = defineMessages({
  en: {
    pending: "pending",
    ready: "ready",
    failed: "failed",
  },
  fr: {
    pending: "en attente",
    ready: "prêt",
    failed: "en échec",
  },
});
