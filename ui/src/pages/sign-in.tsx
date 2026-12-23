import { Button } from "../../../design-system/src/components/Button";
import { useEffect, useState } from "react";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import type { FormEvent, ReactElement } from "react";
import type { OidcStatusBody } from "../api/contract";
import { apiUrl, get } from "../api/http";
import { signIn } from "../api/api";
import { errorMessage } from "../api/errors";
import { Card } from "../parts/card";
import "./sign-in.css";

export const signInPath = "/sign-in";

export function SignIn(): ReactElement {
  const text = useMessages(messages);
  const [id, setId] = useState("");
  const [password, setPassword] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const query = new URLSearchParams(window.location.search);
  const [error, setError] = useState(
    query.get("oidc") === "failed" ? text.oidcFailed : "",
  );
  const [oidc, setOidc] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    void get<OidcStatusBody>("/auth/oidc", { signal: controller.signal })
      .then((result) => {
        if (result.ok) setOidc(result.value.enabled);
      });
    return () => controller.abort();
  }, []);

  async function submit(event: FormEvent): Promise<void> {
    event.preventDefault();
    setSubmitting(true);
    setError("");
    const answer = await signIn({ id, password });
    setSubmitting(false);
    if (answer.ok) {
      setPassword("");
      const next = new URLSearchParams(window.location.search).get("next");
      window.location.assign(
        next === "/cli-login" || next?.startsWith("/cli-login?") ? next : "/",
      );
      return;
    }
    setError(errorMessage(answer.error));
  }

  return (
    <div className="door">
      <Card label={text.signIn}>
        <form className="f" onSubmit={(event) => void submit(event)}>
          {error !== "" && (
            <p className="no" role="alert">
              <i aria-hidden="true" />
              {error}
            </p>
          )}
          <label>
            <span>{text.username}</span>
            <input
              type="text"
              name="id"
              autoComplete="username"
              required
              value={id}
              onChange={(typing) => setId(typing.target.value)}
            />
          </label>
          <label>
            <span>{text.password}</span>
            <input
              type="password"
              name="password"
              autoComplete="current-password"
              required
              value={password}
              onChange={(typing) => setPassword(typing.target.value)}
            />
          </label>
          <Button variant="primary" type="submit" disabled={submitting}>
            {text.signIn}
          </Button>
          {oidc && (
            <Button
              type="button"
              disabled={submitting}
              onClick={() => window.location.assign(apiUrl("/auth/oidc/start", {
                prompt: query.get("oidc") === "failed" ? "login" : undefined,
                next: query.get("next") ?? undefined,
              }))}
            >
              {text.oidc}
            </Button>
          )}
        </form>
      </Card>
    </div>
  );
}

const messages = defineMessages({
  en: {
    oidc: "Sign in with OpenID Connect",
    oidcFailed: "OpenID Connect sign-in failed. Try again with another account or contact your administrator.",
    signIn: "Sign in",
    username: "Username",
    password: "Password",
  },
  fr: {
    oidc: "Se connecter avec OpenID Connect",
    oidcFailed: "La connexion OpenID Connect a échoué. Réessayez avec un autre compte ou contactez votre administrateur.",
    signIn: "Se connecter",
    username: "Nom d'utilisateur",
    password: "Mot de passe",
  },
});
