import { useEffect, useState } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import type { OidcStatusBody } from "../api/contract";
import { apiUrl, get } from "../api/http";
import "./sign-in.css";

export const signInPath = "/sign-in";

export function SignIn() {
  const text = useMessages(messages);
  const query = new URLSearchParams(window.location.search);
  const failed = query.get("oidc") === "failed";
  const next = query.get("next");
  const [enabled, setEnabled] = useState<boolean>();
  useEffect(() => {
    const controller = new AbortController();
    void get<OidcStatusBody>("/auth/oidc", { signal: controller.signal }).then(
      (result) => {
        if (!controller.signal.aborted) setEnabled(result.ok && result.value.enabled);
      },
    );
    return () => controller.abort();
  }, []);

  return (
    <main className="door" data-page="sign-in">
      <h1>ordos</h1>
      <form className="f" action={apiUrl("/auth/oidc/start")} method="get">
        {next && <input type="hidden" name="next" value={next} />}
        {failed && <input type="hidden" name="prompt" value="login" />}
        {(enabled === false || failed) && (
          <p role="alert">{enabled === false ? text.unavailable : text.failed}</p>
        )}
        <Button variant="primary" type="submit" disabled={!enabled}>Login</Button>
      </form>
    </main>
  );
}

const messages = defineMessages({
  en: {
    failed: "Login failed. Try another account or contact your administrator.",
    unavailable: "Login is unavailable. Contact your administrator.",
  },
  fr: {
    failed: "La connexion a échoué. Essayez un autre compte ou contactez votre administrateur.",
    unavailable: "La connexion est indisponible. Contactez votre administrateur.",
  },
});
