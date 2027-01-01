import type { ReactElement } from "react";
import { Notice } from "../../../design-system/src/components/states";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import type { AffectedPath } from "../api/api";

// List affected paths and flag any the publisher cannot change.
export function AffectedPaths({
  paths,
}: {
  paths: AffectedPath[];
}): ReactElement | null {
  const text = useMessages(messages);
  if (paths.length === 0) return null;
  const refused = paths.filter((one) => one.refused).map(({ path }) => path);
  return (
    <section className="dc-kind" aria-label={text.title}>
      <h3>{text.title}</h3>
      <p>{text.what}</p>
      <ul className="dc-paths">
        {paths.map(({ path }) => (
          <li key={path}>
            <code>{path}</code>
          </li>
        ))}
      </ul>
      {refused.length > 0 && (
        <Notice tone="warning">{text.refused(refused.join(", "))}</Notice>
      )}
    </section>
  );
}

const messages = defineMessages({
  en: {
    title: "Affected paths",
    what: "Publishing this draft affects the following workflows and other definitions.",
    refused: (paths: string) =>
      `Your roles do not cover ${paths}, so you cannot publish the draft.`,
  },
  fr: {
    title: "Chemins concernés",
    what: "Les workflows qui fonctionneront autrement, et les autres parties modifiées.",
    refused: (paths) =>
      `Vos rôles ne couvrent pas ${paths} : vous ne pouvez pas publier le brouillon.`,
  },
});
