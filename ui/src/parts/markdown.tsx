import type { ReactNode } from "react";
import Markdown from "react-markdown";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";

export function safeEntryURL(value: string | undefined): string | undefined {
  if (!value) return undefined;
  try {
    const url = new URL(value);
    return url.protocol === "http:" || url.protocol === "https:"
      ? url.href
      : undefined;
  } catch {
    return undefined;
  }
}

export function EntryLink({
  href,
  children,
}: {
  href?: string;
  children: ReactNode;
}) {
  const safe = safeEntryURL(href);
  return safe ? (
    <a href={safe} target="_blank" rel="noreferrer noopener">
      {children}
    </a>
  ) : (
    <span>{children}</span>
  );
}

// Fragments are shown as text by the reader; only complete Markdown is rendered.
export function EntryMarkdown({ children }: { children: string }) {
  const text = useMessages(messages);
  return (
    <div className="entry-markdown">
      <Markdown
        skipHtml
        urlTransform={(url) => safeEntryURL(url) ?? ""}
        components={{
          a: ({ href, children }) => (
            <EntryLink href={href}>{children}</EntryLink>
          ),
          img: ({ src, alt }) => (
            <EntryLink href={typeof src === "string" ? src : undefined}>
              {alt || text.image}
            </EntryLink>
          ),
        }}
      >
        {children}
      </Markdown>
    </div>
  );
}

const messages = defineMessages({
  en: {
    image: "Image",
  },
  fr: {
    image: "Image",
  },
});
