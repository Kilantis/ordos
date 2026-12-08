import type { ReactElement } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./mode-switch.css";

// Form | YAML, on the right of a page's action bar.
export function ModeSwitch({
  yaml,
  show,
}: {
  yaml: boolean;
  show: (yaml: boolean) => void;
}): ReactElement {
  const text = useMessages(messages);
  return (
    <div className="mode-switch" role="group" aria-label={text.display}>
      <Button variant="quiet" aria-pressed={!yaml} onClick={() => show(false)}>
        {text.form}
      </Button>
      <Button variant="quiet" aria-pressed={yaml} onClick={() => show(true)}>
        YAML
      </Button>
    </div>
  );
}

const messages = defineMessages({
  en: { display: "Display", form: "Form" },
  fr: { display: "Affichage", form: "Formulaire" },
});
