import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

const messages = defineMessages({
  en: { notText: (name: string) => `${name} is not UTF-8 text.` },
  fr: { notText: (name) => `${name} n'est pas du texte UTF-8.` },
});

// The text of a file. Fails with a message to show when it is not UTF-8.
export async function readText(file: File): Promise<string> {
  const bytes = await file.arrayBuffer();
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    throw new Error(messages[currentLanguage()].notText(file.name));
  }
}
