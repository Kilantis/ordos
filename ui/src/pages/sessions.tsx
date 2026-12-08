import { ConfirmDialog } from "../../../design-system/src/components/Dialog";
import { Menu } from "../../../design-system/src/components/Menu";
import { useState } from "react";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { useQueryClient } from "@tanstack/react-query";
import type { Session } from "../api/contract";
import { get, mutate } from "../api/http";
import { errorMessage } from "../api/errors";
import { Table } from "../../../design-system/src/components/Table";
import { formatDateTime } from "../format";
import "./sessions.css";
import { Pagination, usePageCursor } from "../parts/pagination";
import { useApiQuery } from "../shell/queries";

export function MySessions() {
  const position = usePageCursor("my-sessions");
  const cache = useQueryClient();
  const text = useMessages(messages);
  const answer = useApiQuery(
    ["my-sessions", position.cursor, position.limit],
    () =>
      get<Session[]>("/auth/sessions", {
        query: { after: position.cursor, limit: position.limit },
      }),
    () => false,
  );
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [selected, setSelected] = useState<string>();
  const items = answer?.ok ? answer.value : [];
  async function revoke(id: string) {
    setBusy(true);
    setError("");
    const result = await mutate<void>(
      "DELETE",
      "/auth/sessions/" + encodeURIComponent(id),
      { responseFormat: "none" },
    );
    setBusy(false);
    if (!result.ok) setError(errorMessage(result.error));
    else {
      setSelected(undefined);
      await cache.invalidateQueries({ queryKey: ["my-sessions"] });
    }
  }
  return (
    <section className="sessions-page" aria-label={text.title}>
      {error && <p role="alert">{error}</p>}
      {answer && !answer.ok && <p role="alert">{errorMessage(answer.error)}</p>}
      {!answer && <p>{text.loading}</p>}
      <Table
        rows={items}
        rowKey={(session) => session.id}
        caption={text.caption}
        columns={[
          {
            key: "session",
            header: text.session,
            cell: (session) => (
              <div className="session-entry">
                <code title={session.id}>
                  {session.id.length > 20
                    ? `${session.id.slice(0, 16)}…`
                    : session.id}
                </code>
                <div className="session-times">
                  <span>{text.created(formatDateTime(session.created))}</span>
                  <span>{text.expires(formatDateTime(session.expires))}</span>
                </div>
              </div>
            ),
          },
        ]}
        rowActions={(session) => (
          <Menu
            label={text.actions(session.id)}
            items={[
              {
                key: "revoke",
                label: text.revoke,
                danger: true,
                disabled: busy,
                onSelect: () => setSelected(session.id),
              },
            ]}
          />
        )}
        empty={answer?.ok ? text.empty : undefined}
      />
      <Pagination
        position={position}
        next={items.length === position.limit ? items.at(-1)?.id : undefined}
        label={text.pages}
        rowCount={items.length}
      />
      <ConfirmDialog
        open={selected !== undefined}
        title={text.confirmTitle}
        description={text.confirmDescription}
        confirmLabel={text.confirm}
        tone="danger"
        busy={busy}
        onCancel={() => setSelected(undefined)}
        onConfirm={() => {
          if (selected) void revoke(selected);
        }}
      />
    </section>
  );
}

const messages = defineMessages({
  en: {
    title: "My sessions",
    loading: "Loading sessions…",
    caption: "Active sessions",
    session: "Session",
    created: (date: string) => `Created ${date}`,
    expires: (date: string) => `Expires ${date}`,
    actions: (id: string) => `Actions for session ${id}`,
    revoke: "Revoke",
    empty: "No active sessions.",
    pages: "Session pages",
    confirmTitle: "Revoke session?",
    confirmDescription:
      "This session will lose access immediately. If it belongs to this browser, you will need to sign in again.",
    confirm: "Revoke session",
  },
  fr: {
    title: "Mes sessions",
    loading: "Chargement des sessions…",
    caption: "Sessions actives",
    session: "Session",
    created: (date) => `Créée le ${date}`,
    expires: (date) => `Expire le ${date}`,
    actions: (id) => `Actions pour la session ${id}`,
    revoke: "Révoquer",
    empty: "Aucune session active.",
    pages: "Pages de sessions",
    confirmTitle: "Révoquer la session ?",
    confirmDescription:
      "Cette session perdra immédiatement son accès. Si elle appartient à ce navigateur, vous devrez vous reconnecter.",
    confirm: "Révoquer la session",
  },
});
