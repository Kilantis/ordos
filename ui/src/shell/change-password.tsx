import { Button } from "../../../design-system/src/components/Button";
import { useRef, useState } from "react";
import type { ReactElement } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { changePassword } from "../api/api";
import { errorMessage } from "../api/errors";
import { Drawer, confirmDiscard } from "../parts/drawer";

// Self-service password change for the signed-in account. Every session it
// holds, this one included, ends once the server accepts the new password,
// so success signs this browser out rather than leaving a stale session.
export function ChangePasswordDrawer({
  close,
}: {
  close: () => void;
}): ReactElement {
  const cache = useQueryClient();
  const text = useMessages(messages);
  const frame = useRef<HTMLDialogElement>(null);
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const dirty = current !== "" || next !== "" || confirmation !== "";

  async function submit(): Promise<void> {
    if (busy) return;
    if (next !== confirmation) {
      setError(text.mismatch);
      return;
    }
    setError(undefined);
    setBusy(true);
    try {
      const answer = await changePassword(current, next);
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        return;
      }
      cache.clear();
      window.location.assign("/sign-in");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Drawer
      frame={frame}
      busy={busy}
      dirty={dirty}
      onClose={close}
      title={text.title}
    >
      <form
        className="drawer__b"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <fieldset disabled={busy}>
          <div className="ds-field">
            <label className="ds-field__label" htmlFor="password-current">
              {text.current}
            </label>
            <input
              id="password-current"
              type="password"
              autoComplete="current-password"
              value={current}
              required
              onChange={(event) => setCurrent(event.target.value)}
            />
          </div>
          <div className="ds-field">
            <label className="ds-field__label" htmlFor="password-next">
              {text.next}
            </label>
            <input
              id="password-next"
              type="password"
              autoComplete="new-password"
              value={next}
              required
              onChange={(event) => setNext(event.target.value)}
            />
          </div>
          <div className="ds-field">
            <label className="ds-field__label" htmlFor="password-confirm">
              {text.confirm}
            </label>
            <input
              id="password-confirm"
              type="password"
              autoComplete="new-password"
              value={confirmation}
              required
              aria-describedby="password-confirm-n"
              onChange={(event) => setConfirmation(event.target.value)}
            />
            <span className="ds-field__hint" id="password-confirm-n">
              {text.hint}
            </span>
          </div>
          {error !== undefined && (
            <p className="iam-warn" role="alert">
              {error}
            </p>
          )}
          <div className="admin-actions">
            <Button variant="primary" type="submit">
              {busy ? text.saving : text.change}
            </Button>
            <Button
              type="button"
              onClick={() => {
                if (confirmDiscard(dirty)) frame.current?.close();
              }}
            >
              {text.cancel}
            </Button>
          </div>
        </fieldset>
      </form>
    </Drawer>
  );
}

const messages = defineMessages({
  en: {
    title: "Change password",
    mismatch: "The new password and its confirmation do not match.",
    current: "Current password",
    next: "New password",
    confirm: "Confirm new password",
    hint: "Changing the password ends every session it holds, including this one.",
    saving: "Saving…",
    change: "Change password",
    cancel: "Cancel",
  },
  fr: {
    title: "Changer le mot de passe",
    mismatch:
      "Le nouveau mot de passe et sa confirmation ne correspondent pas.",
    current: "Mot de passe actuel",
    next: "Nouveau mot de passe",
    confirm: "Confirmer le nouveau mot de passe",
    hint: "Changer le mot de passe met fin à toutes ses sessions, y compris celle-ci.",
    saving: "Enregistrement…",
    change: "Changer le mot de passe",
    cancel: "Annuler",
  },
});
