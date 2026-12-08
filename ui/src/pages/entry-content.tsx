import { Button } from "../../../design-system/src/components/Button";
import { useState } from "react";
import { settings } from "../api/api";
import type { ApiResult } from "../api/http";
import type { ContentPageLike } from "../api/entries";
import { errorMessage } from "../api/errors";
import { EntryMarkdown } from "../parts/markdown";
import { Note } from "../parts/note";
import { useApiQuery } from "../shell/queries";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";

// EntryContent displays one revision of stored text, page by page. It reads
// through the caller's loader, so it serves a knowledge entry, a memory or a
// recorded revision without knowing which it is showing. The resource selects
// which content page size applies.
interface ContentProps {
  cacheKey: unknown[];
  read: (
    revision: number,
    offset: number,
    limit: number,
  ) => Promise<ApiResult<ContentPageLike>>;
  revision: number;
  resource: "knowledge" | "memory";
  mediaType: string;
  passage?: string;
  label?: string;
  onCurrent?: () => void;
}

export function EntryContent(props: ContentProps) {
  return (
    <Content
      key={`${JSON.stringify(props.cacheKey)}:${props.revision}:${props.passage ?? ""}`}
      {...props}
    />
  );
}

function Content({
  cacheKey,
  read,
  revision,
  resource,
  mediaType,
  passage,
  label,
  onCurrent,
}: ContentProps) {
  const text = useMessages(messages);
  const [offsets, setOffsets] = useState<number[]>([0]);
  const offset = offsets.at(-1) ?? 0;
  const config = useApiQuery(["settings"], settings, () => false);
  const limit = config?.ok
    ? Math.min(
        config.value[`${resource}Limits`].contentPageKiB * 1024,
        64 * 1024,
      )
    : undefined;
  const answer = useApiQuery(
    ["entry-content", ...cacheKey, revision, passage, offset, limit],
    () => read(revision, offset, limit ?? 0),
    () => false,
    limit === undefined,
  );
  if (config && !config.ok)
    return <Note error>{errorMessage(config.error)}</Note>;
  if (!answer) return <Note>{text.loading}</Note>;
  if (!answer.ok)
    return (
      <>
        <Note error>{errorMessage(answer.error)}</Note>
        {answer.error.code === "REVISION_CONFLICT" && onCurrent && (
          <Button type="button" variant="outline" onClick={onCurrent}>
            {text.readCurrent}
          </Button>
        )}
      </>
    );
  const page = answer.value;
  const whole = !passage && offset === 0 && page.nextOffset === undefined;
  return (
    <section className="entry-content" aria-label={label ?? text.content}>
      <p className="sub">
        {text.revision(revision)}
        {passage ? text.cited : whole ? "" : text.part(offsets.length)}
      </p>
      {whole && mediaType === "text/markdown" ? (
        <EntryMarkdown>{page.content}</EntryMarkdown>
      ) : (
        <pre className="entry-text">{page.content}</pre>
      )}
      {!passage && (offsets.length > 1 || page.nextOffset !== undefined) && (
        <nav className="pager" aria-label={text.pages}>
          <Button
            type="button"
            variant="outline"
            disabled={offsets.length === 1}
            onClick={() => setOffsets(offsets.slice(0, -1))}
          >
            {text.previous}
          </Button>
          <Button
            type="button"
            variant="outline"
            disabled={page.nextOffset === undefined}
            onClick={() => {
              if (page.nextOffset !== undefined)
                setOffsets([...offsets, page.nextOffset]);
            }}
          >
            {text.next}
          </Button>
        </nav>
      )}
    </section>
  );
}

const messages = defineMessages({
  en: {
    content: "Knowledge entry content",
    loading: "Loading content…",
    readCurrent: "Read current revision",
    revision: (revision: number) => `Revision ${revision}`,
    cited: " · Cited passage",
    part: (part: number) => ` · Part ${part}`,
    pages: "Content pages",
    previous: "Previous content",
    next: "Next content",
  },
  fr: {
    content: "Contenu de l'entrée de connaissance",
    loading: "Chargement du contenu…",
    readCurrent: "Lire la révision actuelle",
    revision: (revision) => `Révision ${revision}`,
    cited: " · Passage cité",
    part: (part) => ` · Partie ${part}`,
    pages: "Pages de contenu",
    previous: "Contenu précédent",
    next: "Contenu suivant",
  },
});
