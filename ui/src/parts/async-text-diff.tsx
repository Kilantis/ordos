import { useEffect, useState } from "react";
import type { DiffLine } from "./text-diff";
import { TextDiffView } from "./text-diff-view";
import { Note } from "./note";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";

export function AsyncTextDiff({
  before,
  after,
}: {
  before: string;
  after: string;
}) {
  const text = useMessages(messages);
  const [answer, setAnswer] = useState<{
    before: string;
    after: string;
    lines?: DiffLine[];
    error?: boolean;
  }>();
  useEffect(() => {
    const worker = new Worker(
      new URL("./text-diff.worker.ts", import.meta.url),
      { type: "module" },
    );
    worker.onmessage = (event: MessageEvent<DiffLine[] | undefined>) =>
      setAnswer({ before, after, lines: event.data });
    worker.onerror = () => setAnswer({ before, after, error: true });
    worker.postMessage({ before, after });
    return () => worker.terminate();
  }, [before, after]);
  if (!answer || answer.before !== before || answer.after !== after)
    return <Note>{text.comparing}</Note>;
  if (answer.error) return <Note error>{text.failed}</Note>;
  if (!answer.lines) return <Note>{text.tooLarge}</Note>;
  if (answer.lines.every((line) => line.type === "context"))
    return <Note>{text.identical}</Note>;
  return <TextDiffView lines={answer.lines} />;
}

const messages = defineMessages({
  en: {
    comparing: "Comparing versions…",
    failed: "Could not compare these versions.",
    tooLarge: "This content is too large to compare.",
    identical: "No textual differences.",
  },
  fr: {
    comparing: "Comparaison des versions…",
    failed: "Impossible de comparer ces versions.",
    tooLarge: "Ce contenu est trop volumineux pour être comparé.",
    identical: "Aucune différence textuelle.",
  },
});
