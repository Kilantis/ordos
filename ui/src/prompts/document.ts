import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

// Instructions attached to one job command.
export interface PromptDocument {
  title: string;
  body: string;
}

export interface DocumentSection {
  title: string;
  start: number;
  end: number;
  level: number;
}
/** Headings inside fenced code are content, not document sections. */
export function documentSections(body: string): DocumentSection[] {
  const text = messages[currentLanguage()];
  const sections: DocumentSection[] = [];
  let offset = 0;
  let fence: { mark: string; length: number } | undefined;
  for (const raw of body.split("\n")) {
    const line = raw.replace(/\r$/, "");
    const boundary = /^\s{0,3}(`{3,}|~{3,})/.exec(line);
    if (boundary) {
      if (!fence) fence = { mark: boundary[1][0], length: boundary[1].length };
      else if (
        boundary[1][0] === fence.mark &&
        boundary[1].length >= fence.length &&
        /^[ \t]*$/.test(line.slice(boundary[0].length))
      )
        fence = undefined;
    } else if (!fence) {
      const heading = /^(#{1,6})\s+(.+)$/.exec(line);
      if (heading) {
        if (sections.length === 0 && offset > 0)
          sections.push({
            title: text.introduction,
            start: 0,
            end: offset,
            level: 0,
          });
        if (sections.length) sections[sections.length - 1].end = offset;
        sections.push({
          title: heading[2],
          start: offset,
          end: body.length,
          level: heading[1].length,
        });
      }
    }
    offset += raw.length + 1;
  }
  return sections.length
    ? sections
    : [{ title: text.document, start: 0, end: body.length, level: 0 }];
}

const messages = defineMessages({
  en: {
    introduction: "Introduction",
    document: "Document",
  },
  fr: {
    introduction: "Introduction",
    document: "Document",
  },
});
