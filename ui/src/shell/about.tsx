import { useState, type ReactElement } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { Dialog } from "../../../design-system/src/components/Dialog";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

export function AboutDialog({
  title,
  version,
  builtAt,
  close,
}: {
  title: string;
  version: string;
  builtAt?: string;
  close: () => void;
}): ReactElement {
  const text = useMessages(messages);
  const [feedback, setFeedback] = useState("");

  async function copy(): Promise<void> {
    const details = `ordos UI ${version}` + (builtAt ? `\nBuilt at ${builtAt}` : "");
    try {
      await navigator.clipboard.writeText(details);
      setFeedback(text.copied);
    } catch {
      setFeedback(text.manual);
    }
  }

  return (
    <Dialog
      open
      title={title}
      description={text.description}
      onClose={close}
      footer={
        <Button variant="primary" onClick={copy}>
          {text.copy}
        </Button>
      }
    >
      <div>
        {text.version} <strong style={{ overflowWrap: "anywhere" }}>{version}</strong>
      </div>
      {builtAt && (
        <div>
          {text.built} <time dateTime={builtAt}>{builtAt.replace("T", " ").replace("Z", " UTC")}</time>
        </div>
      )}
      <div role="status">{feedback}</div>
    </Dialog>
  );
}

const messages = defineMessages({
  en: {
    description: "ordos runs project workflows in containers.",
    version: "Interface build",
    built: "Built on",
    copy: "Copy build information",
    copied: "Build information copied.",
    manual: "Select and copy the build information above manually.",
  },
  fr: {
    description: "ordos exécute les workflows de vos projets dans des conteneurs.",
    version: "Version de l’interface",
    built: "Compilée le",
    copy: "Copier les informations de build",
    copied: "Informations de build copiées.",
    manual: "Sélectionnez et copiez manuellement les informations ci-dessus.",
  },
});
