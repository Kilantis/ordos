import { Button } from "../../../design-system/src/components/Button";
import { useState } from "react";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import type { FormEvent, ReactElement } from "react";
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
  const [error, setError] = useState("");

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
        </form>
      </Card>
    </div>
  );
}

const messages = defineMessages({
  en: {
    signIn: "Sign in",
    username: "Username",
    password: "Password",
  },
  fr: {
    signIn: "Se connecter",
    username: "Nom d'utilisateur",
    password: "Mot de passe",
  },
});
