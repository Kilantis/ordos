import { Button } from "../../../design-system/src/components/Button";
import { useEffect, useState } from "react";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { identity } from "../api/api";
import { mutate } from "../api/http";
import { errorMessage } from "../api/errors";
import { Card } from "../parts/card";
import "./sign-in.css";

export function CliLogin() {
  const text = useMessages(messages);
  const [code, setCode] = useState(
    () => new URLSearchParams(window.location.search).get("code") ?? "",
  );
  const [account, setAccount] = useState("");
  const [error, setError] = useState("");
  const [done, setDone] = useState(false);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    let active = true;
    void identity().then((result) => {
      if (!active) return;
      if (result.ok) setAccount(result.value.id);
      else setError(errorMessage(result.error));
    });
    return () => {
      active = false;
    };
  }, []);
  async function approve() {
    setBusy(true);
    setError("");
    const result = await mutate<void>("POST", "/auth/cli/approve", {
      body: { userCode: code.trim().toUpperCase() },
      responseFormat: "none",
    });
    setBusy(false);
    if (result.ok) setDone(true);
    else setError(errorMessage(result.error));
  }
  return (
    <div className="door">
      <Card label={text.title}>
        {done ? (
          <p>{text.approved}</p>
        ) : (
          <form
            className="f"
            onSubmit={(event) => {
              event.preventDefault();
              void approve();
            }}
          >
            <p>
              {text.authorize(
                account || text.yourAccount,
                window.location.host,
              )}
            </p>
            <p>{text.check}</p>
            <label>
              {text.code}
              <input
                required
                value={code}
                maxLength={32}
                onChange={(event) => setCode(event.target.value)}
                autoComplete="off"
              />
            </label>
            {error && <p role="alert">{error}</p>}
            <Button variant="primary" type="submit" disabled={busy || !account}>
              {text.approve}
            </Button>
            <a href="/">{text.cancel}</a>
            <p>{text.duration}</p>
          </form>
        )}
      </Card>
    </div>
  );
}

const messages = defineMessages({
  en: {
    title: "Connect the ordos CLI",
    approved:
      "Access approved. Return to your terminal. You can close this page.",
    authorize: (account: string, host: string) => (
      <>
        Authorize your terminal to act as <strong>{account}</strong> on{" "}
        {host}, with your current permissions.
      </>
    ),
    yourAccount: "your account",
    check:
      "Continue only if you started this login. Check that the code matches the one shown in your terminal.",
    code: "Terminal code",
    approve: "Authorize this terminal",
    cancel: "Cancel",
    duration:
      "Access lasts up to 30 days. Revoke it at any time from My sessions in the account menu.",
  },
  fr: {
    title: "Connecter la CLI ordos",
    approved:
      "Accès approuvé. Revenez à votre terminal. Vous pouvez fermer cette page.",
    authorize: (account, host) => (
      <>
        Autorisez votre terminal à agir en tant que <strong>{account}</strong>{" "}
        sur {host}, avec vos permissions actuelles.
      </>
    ),
    yourAccount: "votre compte",
    check:
      "Continuez uniquement si vous avez lancé cette connexion. Vérifiez que le code correspond à celui affiché dans votre terminal.",
    code: "Code du terminal",
    approve: "Autoriser ce terminal",
    cancel: "Annuler",
    duration:
      "L'accès dure jusqu'à 30 jours. Révoquez-le à tout moment depuis Mes sessions dans le menu du compte.",
  },
});
