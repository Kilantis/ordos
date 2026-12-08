import type { ReactElement } from "react";
import type { DiffLine } from "./text-diff";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./text-diff-view.css";

const markers: Record<DiffLine["type"], string> = {
  add: "+",
  remove: "-",
  context: " ",
};

export function TextDiffView({ lines }: { lines: DiffLine[] }): ReactElement {
  const text = useMessages(messages);
  return (
    <pre className="text-diff" aria-label={text.differences}>
      {lines.map((line, index) => (
        <div
          key={index}
          className={
            line.type === "context"
              ? "text-diff__line"
              : `text-diff__line text-diff__line--${line.type}`
          }
        >
          <span>{markers[line.type]}</span>
          <span>{line.text}</span>
        </div>
      ))}
    </pre>
  );
}

const messages = defineMessages({
  en: {
    differences:
      "Line differences: added lines start with a plus sign, removed lines with a minus sign",
  },
  fr: {
    differences:
      "Différences ligne par ligne : les lignes ajoutées commencent par un signe plus, les lignes supprimées par un signe moins",
  },
});
