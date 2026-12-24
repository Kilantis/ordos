import { AccountMenu as AccountControl } from "../../../design-system/src/components/AccountMenu";
import { useQueryClient } from "@tanstack/react-query";
import { errorMessage } from "../api/errors";
import { useState } from "react";
import type { ReactElement, ReactNode } from "react";
import { useNavigate, useLocation } from "@tanstack/react-router";
import { identity, signOut } from "../api/api";
import { setLogoutPending } from "../api/http";
import { useApiQuery } from "./queries";
import { PageHeaderProvider, PageActionsProvider } from "./actions";
import { AppShell } from "../../../design-system/src/components/AppShell";
import { LanguageMenu } from "../../../design-system/src/components/LanguageMenu";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { clearPagePositions } from "../parts/pagination";
import { AboutDialog } from "./about";
import { Breadcrumbs } from "./breadcrumbs";
import { ChangePasswordDrawer } from "./change-password";
import { Navigation } from "./navigation";
import { PageAccess } from "./page-access";
import { ThemeSwitch } from "./theme";

const buildVersion = import.meta.env.VITE_BUILD_VERSION ?? "dev";

export function Shell({ children }: { children?: ReactNode }): ReactElement {
  const { pathname } = useLocation();
  const [actions, setActions] = useState<HTMLDivElement | null>(null);
  return (
    <PageHeaderProvider>
      <PageActionsProvider target={actions}>
        <AppShell
          brand="ordos"
          renderNavigation={(compact) => (
            <Navigation path={pathname} compact={compact} />
          )}
          breadcrumbs={<Breadcrumbs />}
          account={<AccountMenu />}
          actions={<div className="ds-page-actions page-actions" ref={setActions} />}
          version={buildVersion}
        >
          <div className="page">
            <PageAccess>{children}</PageAccess>
          </div>
        </AppShell>
      </PageActionsProvider>
    </PageHeaderProvider>
  );
}

function AccountMenu(): ReactElement {
  const session = useApiQuery(["identity"], identity, () => false);
  const navigate = useNavigate();
  const cache = useQueryClient();
  const text = useMessages(messages);
  const [error, setError] = useState("");
  const [signingOut, setSigningOut] = useState(false);
  const [aboutOpen, setAboutOpen] = useState(false);
  const [changingPassword, setChangingPassword] = useState(false);
  async function logout() {
    if (signingOut) return;
    setSigningOut(true);
    setLogoutPending(true);
    const result = await signOut();
    if (!result.ok) {
      setLogoutPending(false);
      setSigningOut(false);
      setError(errorMessage(result.error));
      return;
    }
    cache.clear();
    clearPagePositions();
    window.location.assign(result.value || "/sign-in");
  }
  return (
    <div className="ds-account-controls">
      <LanguageMenu />
      <ThemeSwitch />
      {session?.ok && (
        <AccountControl
          name={session.value.id}
          items={[
            {
              key: "sessions",
              label: text.sessions,
              onSelect: () => {
                void navigate({ to: "/sessions" });
              },
            },
            ...(session.value.kind === "session" ||
            session.value.kind === "cli-token"
              ? [
                  {
                    key: "password",
                    label: text.changePassword,
                    onSelect: () => setChangingPassword(true),
                  },
                ]
              : []),
            {
              key: "about",
              label: text.about,
              onSelect: () => setAboutOpen(true),
            },
            {
              key: "signout",
              label: signingOut ? text.signingOut : text.signOut,
              disabled: signingOut,
              onSelect: () => {
                void logout();
              },
            },
          ]}
        />
      )}
      {aboutOpen && (
        <AboutDialog
          title={text.about}
          version={buildVersion}
          builtAt={import.meta.env.PROD ? import.meta.env.VITE_BUILD_TIME : undefined}
          close={() => setAboutOpen(false)}
        />
      )}
      {error && <span role="alert">{error}</span>}
      {changingPassword && (
        <ChangePasswordDrawer close={() => setChangingPassword(false)} />
      )}
    </div>
  );
}

const messages = defineMessages({
  en: {
    about: "About ordos",
    sessions: "My sessions",
    changePassword: "Change password",
    signingOut: "Signing out…",
    signOut: "Sign out",
  },
  fr: {
    about: "À propos d’ordos",
    sessions: "Mes sessions",
    changePassword: "Changer le mot de passe",
    signingOut: "Déconnexion…",
    signOut: "Se déconnecter",
  },
});
