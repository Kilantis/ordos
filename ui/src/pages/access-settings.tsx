import { Plus } from "../../../design-system/src/components/icons";
import { FormPanel } from "../../../design-system/src/components/FormPanel";
import { Properties } from "../../../design-system/src/components/Properties";
import { Checkbox } from "../../../design-system/src/components/Checkbox";
import "./credential-lists.css";
import "./access-settings.css";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Button } from "../../../design-system/src/components/Button";
import { Link, useLocation, useRouter } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { ReactElement } from "react";
import { useEffect, useRef, useState } from "react";
import { Drawer, confirmDiscard } from "../parts/drawer";
import {
  accounts,
  deleteAccount,
  deleteKey,
  deleteRegistry,
  deleteRole,
  deleteSecret,
  deleteSigningKey,
  generateKey,
  keys,
  permissions as fetchPermissions,
  putRegistry,
  putRole,
  putSecret,
  registries,
  revokeSession,
  role as fetchRole,
  roles as fetchRoles,
  rotateSigningKey,
  secretAudit,
  secrets,
  serviceAccountJwksUrl,
  sessions,
  signingKeys,
  writeAccount,
  setUserPassword,
  workloadDiscovery,
} from "../api/api";
import type {
  Account,
  PermissionDescriptor,
  RoleDescriptor,
  RoleSummary,
} from "../api/api";
import { assignmentLabel } from "../api/assignments";
import { errorMessage } from "../api/errors";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { formatDateTime } from "../format";
import { Pagination, usePageCursor } from "../parts/pagination";
import { FilterTags } from "../parts/filter-tags";
import type { FilterTag } from "../parts/filter-tags";
import { Note } from "../parts/note";
import { useApiQuery } from "../shell/queries";
import { Menu } from "../../../design-system/src/components/Menu";
import { Table } from "../../../design-system/src/components/Table";
import {
  Preview,
  usePreviewFits,
} from "../../../design-system/src/components/Preview";
import { PageActions, useTrail } from "../shell/actions";
import { ModeSwitch } from "../parts/mode-switch";
import { AssignmentList } from "../parts/role-assignments";
import { ConfigurationSource } from "./configuration-source";
import { useAllowed } from "../shell/permissions";
import { Assignments } from "./iam-assignments";

// The shell wires one route per section; each export draws that section only.
export type IamSection = "users" | "services" | "assignments" | "roles";
export type CredentialsSection = "secrets" | "audit" | "registries";

type AccountKind = "users" | "serviceAccounts";

function byName(a: { name: string }, b: { name: string }): number {
  return a.name.localeCompare(b.name);
}

const naming = {
  users: {
    label: "users",
    add: "addUser",
    table: "userAccounts",
    intro: "userIntro",
  },
  serviceAccounts: {
    label: "serviceAccounts",
    add: "addServiceAccount",
    table: "serviceAccountList",
    intro: "serviceAccountIntro",
  },
} as const;

export function IAM({ section }: { section: IamSection }): ReactElement {
  return (
    <div className="admin-layout admin-layout--one">
      {section === "users" && <Accounts kind="users" />}
      {section === "services" && <Accounts kind="serviceAccounts" />}
      {section === "assignments" && <Assignments />}
      {section === "roles" && <Roles />}
    </div>
  );
}

// Kept for callers written before identity moved to its own pages.
export function Access(): ReactElement {
  return <IAM section="users" />;
}

// One component per IAM route; router.tsx redirects the old ?section= URL
// to the matching path.
export function IAMUsers(): ReactElement {
  return <IAM section="users" />;
}
export function IAMServiceAccounts(): ReactElement {
  return <IAM section="services" />;
}
export function IAMRoles(): ReactElement {
  return <IAM section="roles" />;
}

export function Credentials({
  section,
}: {
  section: CredentialsSection;
}): ReactElement {
  return (
    <div className="admin-layout admin-layout--one">
      {section === "secrets" && <Secrets />}
      {section === "audit" && <SecretAudit />}
      {section === "registries" && <Registries />}
    </div>
  );
}

function Accounts({ kind }: { kind: AccountKind }): ReactElement {
  const text = useMessages(messages);
  const label = text[naming[kind].label];
  const add = text[naming[kind].add];
  const table = text[naming[kind].table];
  const accountFilterFields = [
    {
      key: "name",
      label: text.name,
      default: true,
      placeholder: text.searchName,
    },
  ];
  const cache = useQueryClient();
  const [name, setName] = useState("");
  const position = usePageCursor(`${kind}:${name}`);
  const answer = useApiQuery(
    [kind, position.cursor, position.limit, name],
    () => accounts(kind, position.cursor, position.limit, name || undefined),
    () => false,
  );
  const accountList = answer?.ok ? answer.value : [];
  const [localOpen, setLocalOpen] = useState<string>();
  const [localCreating, setLocalCreating] = useState(false);
  const router = useRouter();
  const panel = useLocation({
    select: (location) =>
      (
        location.state as typeof location.state & {
          accountPanel?: { id?: string; adding?: boolean };
        }
      ).accountPanel,
  });
  const open = kind === "users" ? panel?.id : localOpen;
  const creating = kind === "users" ? panel?.adding === true : localCreating;
  function changePanel(
    next: { id?: string; adding?: boolean } | undefined,
  ): void {
    if (!next) {
      if (panel) router.history.back({ ignoreBlocker: true });
      return;
    }
    const state = { ...router.state.location.state, accountPanel: next };
    if (panel)
      router.history.replace(router.state.location.href, state, {
        ignoreBlocker: true,
      });
    else
      router.history.push(router.state.location.href, state, {
        ignoreBlocker: true,
      });
  }
  function setOpen(id: string | undefined): void {
    if (kind === "users") changePanel(id ? { id } : undefined);
    else setLocalOpen(id);
  }
  function setCreating(adding: boolean): void {
    if (kind === "users") changePanel(adding ? { adding: true } : undefined);
    else setLocalCreating(adding);
  }
  const detail = useLocation({
    select: (location) =>
      (
        location.state as typeof location.state & {
          accountDetail?: { id: string; kind: AccountKind };
        }
      ).accountDetail,
  });
  const [previewView, setPreviewView] = useState<{
    id: string;
    full: boolean;
  }>();
  const view = detail?.kind === kind ? { ...detail, full: true } : previewView;
  function setView(next: { id: string; full: boolean } | undefined): void {
    if (kind !== "users") {
      setPreviewView(next);
      return;
    }
    if (next?.full) {
      setPreviewView(undefined);
      const state = {
        ...router.state.location.state,
        accountDetail: { id: next.id, kind },
      };
      if (detail?.kind === kind)
        router.history.replace(router.state.location.href, state);
      else router.history.push(router.state.location.href, state);
    } else {
      setPreviewView(next);
      if (detail?.kind === kind) router.history.back();
    }
  }
  const preview = usePreviewFits({ minListWidth: 360, minPanelWidth: 340 });
  const viewing = accountList.find((account) => account.id === view?.id);
  useEffect(() => {
    if (view && !view.full && !preview.fits) setView({ ...view, full: true });
  }, [preview.fits]);
  useTrail(
    () => (view?.full ? view.id : null),
    [view?.full, view?.id],
    () => setView(undefined),
  );
  const [message, setMessage] = useState("");
  const [failure, setFailure] = useState("");
  const [busy, setBusy] = useState<string>();
  const opened = accountList.find((account) => account.id === open);

  async function refresh(): Promise<void> {
    await cache.invalidateQueries({ queryKey: [kind] });
  }

  function report(text: string): void {
    setMessage(text);
    setFailure("");
  }

  function openAccount(id: string): void {
    if (kind !== "users") setCreating(false);
    setOpen(id);
    setMessage("");
    setFailure("");
  }

  async function remove(id: string): Promise<void> {
    if (busy !== undefined) return;
    if (!window.confirm(text.removeAccountConfirm(id))) return;
    setBusy(id);
    try {
      const answer = await deleteAccount(kind, id);
      if (!answer.ok) {
        setFailure(errorMessage(answer.error));
        return;
      }
      if (open === id) setOpen(undefined);
      report(text.accountRemoved(id));
      await refresh();
    } finally {
      setBusy(undefined);
    }
  }

  function viewAccount(account: Account, full = false) {
    setView({ id: account.id, full: full || !preview.fits });
  }
  function accountActions(account: Account, editing = true) {
    return (
      <div className="user-actions">
        {editing && (
          <IconButton
            label={text.editItem(account.id)}
            disabled={busy !== undefined}
            onClick={() => openAccount(account.id)}
          >
            <svg
              width="16"
              height="16"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.7"
              aria-hidden="true"
            >
              <path d="m16 3 5 5-12 12-6 1 1-6Z M14 5l5 5" />
            </svg>
          </IconButton>
        )}
        <Menu
          label={text.actionsFor(account.id)}
          items={[
            {
              key: "view",
              label: text.viewItem(account.id),
              onSelect: () => viewAccount(account, true),
            },
            {
              key: "edit",
              label: text.editItem(account.id),
              disabled: busy !== undefined,
              onSelect: () => openAccount(account.id),
            },
            {
              key: "remove",
              label: text.removeItem(account.id),
              danger: true,
              disabled: busy !== undefined,
              onSelect: () => void remove(account.id),
            },
          ]}
        />
      </div>
    );
  }
  function properties(account: Account) {
    return (
      <dl className="user-properties">
        <dt>{text.identifier}</dt>
        <dd>{account.id}</dd>
        <dt>{text.roles}</dt>
        <dd>{account.roles.map(assignmentLabel).join(", ") || text.noRoles}</dd>
        <dt>{text.signIn}</dt>
        <dd>{kind === "users" ? text.password : text.ed25519Key}</dd>
        {kind === "serviceAccounts" && (
          <ServiceAccountPublicIdentity publicId={account.publicId} />
        )}
      </dl>
    );
  }

  return (
    <section className="admin-card admin-wide accounts-page" aria-label={label}>
      <PageActions>
        {view?.full && viewing ? (
          <>
            <Button variant="quiet" onClick={() => setView(undefined)}>
              {text.backTo(label)}
            </Button>
            <div className="user-page-actions">{accountActions(viewing)}</div>
          </>
        ) : (
          <Button
            variant="quiet"
            type="button"
            onClick={() => {
              setCreating(true);
              setOpen(undefined);
              setMessage("");
              setFailure("");
            }}
          >
            <svg
              width="16"
              height="16"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.7"
              aria-hidden="true"
            >
              <path d="M12 5v14M5 12h14" />
            </svg>{" "}
            {add}
          </Button>
        )}
      </PageActions>

      {answer === undefined && <Note>{text.readingAccounts}</Note>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {failure !== "" && <Note error>{failure}</Note>}

      {creating && (
        <NewAccount
          kind={kind}
          onClose={() => setCreating(false)}
          onSaved={async (id) => {
            report(text.accountAdded(id));
            setCreating(false);
            await refresh();
          }}
        />
      )}

      <div
        className="user-results"
        ref={preview.ref}
        data-preview={Boolean(viewing && !view?.full)}
      >
        {view?.full && viewing ? (
          <section
            className="user-detail"
            aria-label={text.accountTitle(viewing.id)}
          >
            <h2>{viewing.id}</h2>
            {properties(viewing)}
          </section>
        ) : (
          <>
            <div className="user-list">
              <FilterTags
                fields={accountFilterFields}
                tags={name === "" ? [] : [{ field: "name", value: name }]}
                onChange={(tags: FilterTag[]) =>
                  setName(tags.find((tag) => tag.field === "name")?.value ?? "")
                }
                label={text.filters(label)}
              />

              <div className="users-table">
                <Table
                  mobileMetadata={(account) =>
                    account.roles.length
                      ? text.rolesList(account.roles.map(assignmentLabel).join(", "))
                      : text.noRoles
                  }
                  caption={table}
                  rows={accountList}
                  empty={
                    answer?.ok
                      ? name
                        ? text.noMatchingAccounts
                        : text.noAccounts
                      : undefined
                  }
                  rowKey={(account) => account.id}
                  onRowActivate={(account) => {
                    if (busy === undefined) viewAccount(account);
                  }}
                  isRowSelected={(account) => account.id === viewing?.id}
                  columns={[
                    {
                      key: "id",
                      header: kind === "users" ? text.user : text.identifier,
                      cell: (account) => (
                        <div className="user-person">
                          <span className="user-initials" aria-hidden="true">
                            {account.id
                              .split(/[ ._-]+/)
                              .map((part) => part[0])
                              .join("")
                              .slice(0, 2)
                              .toUpperCase()}
                          </span>
                          <button
                            className="user-name"
                            onClick={() => viewAccount(account, true)}
                          >
                            {account.id}
                          </button>
                        </div>
                      ),
                    },
                    {
                      key: "roles",
                      secondary: true,
                      header: text.roles,
                      width: "35%",
                      cell: (account) =>
                        account.roles.length ? (
                          <AssignmentList roles={account.roles} />
                        ) : (
                          text.noRoles
                        ),
                    },
                  ]}
                  rowActions={(account) => accountActions(account, false)}
                />
              </div>
              <Pagination
                position={position}
                next={
                  answer?.ok && answer.value.length === position.limit
                    ? answer.value.at(-1)?.id
                    : undefined
                }
                label={text.pages(label)}
                rowCount={answer?.ok ? accountList.length : undefined}
              />
            </div>
            {viewing && (
              <Preview
                title={viewing.id}
                onClose={() => setView(undefined)}
                onOpenFullPage={() => viewAccount(viewing, true)}
                actions={accountActions(viewing)}
                defaultWidth={280}
                minWidth={240}
                maxWidth={Math.max(240, preview.width - 360)}
                onPrevious={
                  accountList.indexOf(viewing) > 0
                    ? () =>
                        viewAccount(
                          accountList[accountList.indexOf(viewing) - 1],
                        )
                    : undefined
                }
                onNext={
                  accountList.indexOf(viewing) < accountList.length - 1
                    ? () =>
                        viewAccount(
                          accountList[accountList.indexOf(viewing) + 1],
                        )
                    : undefined
                }
              >
                {properties(viewing)}
              </Preview>
            )}
          </>
        )}
      </div>

      {opened !== undefined && (
        <AccountDrawer
          key={opened.id}
          kind={kind}
          account={opened}
          onClose={() => setOpen(undefined)}
          onSaved={async (text) => {
            report(text);
            await refresh();
          }}
        />
      )}

      <p className="admin-feedback" role="status">
        {message}
      </p>
    </section>
  );
}

function NewAccount({
  kind,
  onClose,
  onSaved,
}: {
  kind: AccountKind;
  onClose: () => void;
  onSaved: (id: string) => Promise<void>;
}): ReactElement {
  const frame = useRef<HTMLDialogElement>(null);
  const [id, setId] = useState("");
  const [password, setPassword] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const dirty = id !== "" || password !== "" || name !== "";
  const text = useMessages(messages);

  async function submit(): Promise<void> {
    if (busy) return;
    setError(undefined);
    setBusy(true);
    try {
      const answer = await writeAccount(
        kind,
        id,
        { name, ...(kind === "users" ? { password } : {}) },
        true,
      );
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        return;
      }
      await onSaved(id);
    } finally {
      setBusy(false);
    }
  }

  return (
    <Drawer
      frame={frame}
      busy={busy}
      dirty={dirty}
      onClose={onClose}
      title={text[naming[kind].add]}
    >
      <form
        className="drawer__b"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <fieldset disabled={busy}>
          <div className="fld">
            <label className="fld__k" htmlFor={`${kind}-id`}>
              {kind === "users" ? text.username : text.identifier}
            </label>
            <input
              id={`${kind}-id`}
              value={id}
              required
              autoFocus
              spellCheck={false}
              aria-describedby={`${kind}-id-n`}
              onChange={(event) => setId(event.target.value)}
            />
            <span className="fld__n" id={`${kind}-id-n`}>
              {text.idHint}
            </span>
          </div>
          {kind === "users" && (
            <div className="fld">
              <label className="fld__k" htmlFor={`${kind}-password`}>
                {text.password}
              </label>
              <input
                id={`${kind}-password`}
                type="password"
                autoComplete="new-password"
                value={password}
                aria-describedby={`${kind}-password-n`}
                onChange={(event) => setPassword(event.target.value)}
              />
              <span className="fld__n" id={`${kind}-password-n`}>
                {text.passwordHint}
              </span>
            </div>
          )}
          <div className="fld">
            <label className="fld__k" htmlFor={`${kind}-name`}>
              {text.name}
            </label>
            <input
              id={`${kind}-name`}
              value={name}
              maxLength={200}
              onChange={(event) => setName(event.target.value)}
            />
          </div>
          {error !== undefined && (
            <p className="iam-warn" role="alert">
              {error}
            </p>
          )}
          <div className="admin-actions">
            <Button variant="primary" type="submit">
              {busy ? text.creating : text.createAccount}
            </Button>
            <Button
              variant="outline"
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

// Account details and authentication credentials share the drawer.
function AccountDrawer({
  kind,
  account,
  onClose,
  onSaved,
}: {
  kind: AccountKind;
  account: Account;
  onClose: () => void;
  onSaved: (message: string) => Promise<void>;
}): ReactElement {
  const can = useAllowed();
  const frame = useRef<HTMLDialogElement>(null);
  const [password, setPassword] = useState("");
  const [name, setName] = useState(account.name);
  const [enabled, setEnabled] = useState(account.enabled);
  const [savedDetails, setSavedDetails] = useState({
    name: account.name,
    enabled: account.enabled,
  });
  const detailsDirty =
    name !== savedDetails.name || enabled !== savedDetails.enabled;
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const dirty = password !== "" || detailsDirty;
  const text = useMessages(messages);

  async function submit(): Promise<void> {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const answer = await setUserPassword(account.id, password);
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        return;
      }
      setPassword("");
      await onSaved(text.accountSaved(account.id));
    } finally {
      setBusy(false);
    }
  }

  async function saveDetails(): Promise<void> {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const result = await writeAccount(kind, account.id, { name, enabled });
      if (!result.ok) {
        setError(errorMessage(result.error));
        return;
      }
      setSavedDetails({ name, enabled });
      await onSaved(text.accountUpdated(account.id));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Drawer
      frame={frame}
      busy={busy}
      dirty={dirty}
      onClose={onClose}
      title={text.editItem(account.id)}
    >
      <div className="drawer__b">
        <p>
          {text.rolesLine(account.roles.map(assignmentLabel).join(", ") || text.noRole)}{" "}
          <Link to="/iam/assignments">{text.manageRoles}</Link>
        </p>
        {can(kind === "users" ? "update-user" : "update-service-account") && (
          <form
            onSubmit={(event) => {
              event.preventDefault();
              void saveDetails();
            }}
          >
            <fieldset disabled={busy}>
              <div className="fld">
                <label className="fld__k" htmlFor="account-name">
                  {text.name}
                </label>
                <input
                  id="account-name"
                  value={name}
                  maxLength={200}
                  onChange={(event) => setName(event.target.value)}
                />
              </div>
              <label>
                <input
                  type="checkbox"
                  checked={enabled}
                  onChange={(event) => setEnabled(event.target.checked)}
                />{" "}
                {text.enabled}
              </label>
              <div className="admin-actions">
                <Button
                  type="submit"
                  variant="primary"
                  disabled={!detailsDirty}
                >
                  {text.saveAccount}
                </Button>
              </div>
            </fieldset>
          </form>
        )}
        {error !== undefined && <Note error>{error}</Note>}
        {kind === "users" && can("reset-user-password") && (
          <form
            onSubmit={(event) => {
              event.preventDefault();
              void submit();
            }}
          >
            <fieldset disabled={busy}>
              {kind === "users" && (
                <div className="fld">
                  <label className="fld__k" htmlFor={`${account.id}-password`}>
                    {text.newPassword}
                  </label>
                  <input
                    id={`${account.id}-password`}
                    type="password"
                    autoComplete="new-password"
                    value={password}
                    aria-describedby={`${account.id}-password-n`}
                    onChange={(event) => setPassword(event.target.value)}
                  />
                  <span className="fld__n" id={`${account.id}-password-n`}>
                    {text.passwordRevokes}
                  </span>
                </div>
              )}
              <div className="admin-actions">
                <Button
                  variant="primary"
                  type="submit"
                  disabled={password === ""}
                >
                  {busy ? text.saving : text.applyChanges}
                </Button>
              </div>
            </fieldset>
          </form>
        )}
        <Sessions kind={kind} id={account.id} />
        {kind === "serviceAccounts" && (
          <Keys id={account.id} publicId={account.publicId} />
        )}
      </div>
    </Drawer>
  );
}

function Sessions({
  kind,
  id,
}: {
  kind: AccountKind;
  id: string;
}): ReactElement {
  const cache = useQueryClient();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState<string>();
  const position = usePageCursor(`${kind}:${id}`);
  const answer = useApiQuery(
    ["sessions", kind, id, position.cursor, position.limit],
    () => sessions(kind, id, position.cursor, position.limit),
    () => false,
  );
  const sessionList = answer?.ok ? answer.value : [];
  const text = useMessages(messages);

  async function revoke(session: string): Promise<void> {
    if (busy !== undefined) return;
    setBusy(session);
    setError("");
    try {
      const result = await revokeSession(kind, id, session);
      if (!result.ok) {
        setError(errorMessage(result.error));
        return;
      }
      await cache.invalidateQueries({ queryKey: ["sessions", kind, id] });
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <div className="iam-sub">
      <h4>{text.sessions}</h4>
      {answer === undefined && <p>{text.loadingSessions}</p>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {error !== "" && <Note error>{error}</Note>}
      <ul className="admin-permissions" aria-label={text.sessionsOf(id)}>
        {sessionList.map((session) => (
          <li key={session.id}>
            <span>
              {formatDateTime(session.created)}
              <small>{text.ends(formatDateTime(session.expires))}</small>
            </span>
            <Button
              variant="outline"
              type="button"
              disabled={busy !== undefined}
              onClick={() => void revoke(session.id)}
            >
              {busy === session.id ? text.revoking : text.revoke}
            </Button>
          </li>
        ))}
        {answer?.ok && sessionList.length === 0 && (
          <li>
            <span>{text.noSessions}</span>
          </li>
        )}
      </ul>
      <Pagination
        position={position}
        next={
          answer?.ok && answer.value.length === position.limit
            ? answer.value.at(-1)?.id
            : undefined
        }
        label={text.sessionPages}
      />
    </div>
  );
}

function ServiceAccountPublicIdentity({ publicId }: { publicId?: string }) {
  const discovery = useApiQuery(
    ["workload-discovery"],
    workloadDiscovery,
    () => false,
  );
  const text = useMessages(messages);
  const jwksUrl =
    publicId && discovery?.ok && discovery.value.issuer
      ? new URL(
          serviceAccountJwksUrl(publicId),
          discovery.value.issuer,
        ).toString()
      : undefined;

  return (
    <>
      <dt>{text.publicId}</dt>
      <dd>
        <code>{publicId ?? text.unavailable}</code>
      </dd>
      <dt>{text.jwks}</dt>
      <dd>
        {jwksUrl ? <a href={jwksUrl}>{jwksUrl}</a> : text.addressUnavailable}
      </dd>
    </>
  );
}

// Generated credentials are returned once; the server retains only the public key.
function Keys({
  id,
  publicId,
}: {
  id: string;
  publicId?: string;
}): ReactElement {
  const cache = useQueryClient();
  const position = usePageCursor(id);
  const answer = useApiQuery(
    ["keys", id, position.cursor, position.limit],
    () => keys(id, position.cursor, position.limit),
    () => false,
  );
  const keyList = answer?.ok ? answer.value : [];

  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState<string>();
  const text = useMessages(messages);

  async function generate(): Promise<void> {
    if (busy !== undefined) return;
    setBusy("generate");
    setError("");
    try {
      const answer = await generateKey(id);
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        return;
      }
      const url = URL.createObjectURL(
        new Blob([answer.value], { type: "application/json" }),
      );
      const link = document.createElement("a");
      link.href = url;
      link.download = `ordos-${id}-credentials.json`;
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      setMessage(text.downloaded);
      await cache.invalidateQueries({ queryKey: ["keys", id] });
    } finally {
      setBusy(undefined);
    }
  }

  async function remove(key: string): Promise<void> {
    if (busy !== undefined) return;
    if (!window.confirm(text.removeKeyConfirm(key))) return;
    setBusy(key);
    setError("");
    try {
      const answer = await deleteKey(id, key);
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        return;
      }
      setMessage(text.keyRemoved(key));
      await cache.invalidateQueries({ queryKey: ["keys", id] });
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <div className="iam-sub">
      <h4>{text.keys}</h4>
      <dl className="user-properties">
        <ServiceAccountPublicIdentity publicId={publicId} />
      </dl>
      {answer === undefined && <p>{text.loadingKeys}</p>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {error !== "" && <Note error>{error}</Note>}
      <ul className="admin-permissions" aria-label={text.keysOf(id)}>
        {keyList.map((key) => (
          <li key={key.id}>
            <span>
              {key.id}
              <small className="admin-code">{key.publicKey}</small>
            </span>
            <Button
              variant="danger"
              type="button"
              disabled={busy !== undefined}
              aria-label={text.removeKey(key.id)}
              onClick={() => void remove(key.id)}
            >
              {busy === key.id ? text.removing : text.remove}
            </Button>
          </li>
        ))}
        {answer?.ok && keyList.length === 0 && (
          <li>
            <span>{text.noKeys}</span>
          </li>
        )}
      </ul>
      <Pagination
        position={position}
        next={
          answer?.ok && answer.value.length === position.limit
            ? answer.value.at(-1)?.id
            : undefined
        }
        label={text.keyPages}
      />
      <form
        className="iam-line"
        onSubmit={(event) => {
          event.preventDefault();
          void generate();
        }}
      >
        <fieldset disabled={busy !== undefined}>
          <Button variant="outline" type="submit">
            {busy === "generate" ? text.generating : text.generateKey}
          </Button>
        </fieldset>
      </form>
      <p className="admin-feedback" role="status">
        {message}
      </p>
    </div>
  );
}

function Roles(): ReactElement {
  const cache = useQueryClient();
  const can = useAllowed();
  const mayUpdate = can("put-role") === true;
  const mayDelete = can("delete-role") === true;
  const mayRead = can("read-role") === true;
  const rolesAnswer = useApiQuery(["roles"], fetchRoles, () => false);
  const permissionsAnswer = useApiQuery(
    ["permissions"],
    fetchPermissions,
    () => false,
  );
  const roleList = rolesAnswer?.ok ? rolesAnswer.value : [];
  const permissionList = permissionsAnswer?.ok
    ? [...permissionsAnswer.value].sort(byName)
    : [];
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<string>();
  const [message, setMessage] = useState("");
  const [failure, setFailure] = useState("");
  const [busy, setBusy] = useState(false);
  const text = useMessages(messages);

  async function refresh(): Promise<void> {
    await cache.invalidateQueries({ queryKey: ["roles"] });
  }

  async function remove(role: RoleSummary): Promise<void> {
    if (busy) return;
    if (!window.confirm(text.deleteRoleConfirm(role.name))) return;
    setBusy(true);
    setFailure("");
    try {
      const answer = await deleteRole(role.name);
      if (!answer.ok) {
        setFailure(errorMessage(answer.error));
        return;
      }
      setMessage(text.roleDeleted(role.name));
      await refresh();
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="admin-card admin-wide" aria-label={text.roles}>
      <PageActions>
        {mayUpdate && (
          <Button variant="quiet" onClick={() => setCreating(true)}>
            {text.addRole}
          </Button>
        )}
      </PageActions>
      {(rolesAnswer === undefined || permissionsAnswer === undefined) && (
        <Note>{text.readingCatalog}</Note>
      )}
      {rolesAnswer !== undefined && !rolesAnswer.ok && (
        <Note error>{errorMessage(rolesAnswer.error)}</Note>
      )}
      {permissionsAnswer !== undefined && !permissionsAnswer.ok && (
        <Note error>{errorMessage(permissionsAnswer.error)}</Note>
      )}
      {failure !== "" && <Note error>{failure}</Note>}
      <Table
        caption={text.roles}
        rows={roleList}
        rowKey={(role) => role.name}
        columns={[
          {
            key: "name",
            header: text.name,
            cell: (role) =>
              mayRead ? (
                <button
                  className="user-name"
                  aria-label={text.openRole(role.name)}
                  onClick={() => setEditing(role.name)}
                >
                  {role.name}
                </button>
              ) : (
                role.name
              ),
          },
          {
            key: "kind",
            header: text.type,
            cell: (role) => (role.builtin ? text.builtIn : text.custom),
          },
        ]}
        onRowActivate={mayRead ? (role) => setEditing(role.name) : undefined}
        rowActions={(role) =>
          mayRead || (!role.builtin && mayDelete) ? (
            <Menu
              label={text.actionsFor(role.name)}
              items={[
                ...(mayRead
                  ? [
                      {
                        key: "open",
                        label: text.view,
                        onSelect: () => setEditing(role.name),
                      },
                    ]
                  : []),
                ...(!role.builtin && mayDelete
                  ? [
                      {
                        key: "delete",
                        label: text.deleteRole,
                        danger: true,
                        disabled: busy,
                        onSelect: () => void remove(role),
                      },
                    ]
                  : []),
              ]}
            />
          ) : null
        }
      />
      {rolesAnswer?.ok && roleList.length === 0 && (
        <Note>{text.noRolesConfigured}</Note>
      )}

      {mayUpdate && creating && (
        <RoleDrawer
          permissions={permissionList}
          permissionsReady={permissionsAnswer?.ok === true}
          onClose={() => setCreating(false)}
          onSaved={async (text) => {
            setMessage(text);
            setCreating(false);
            await refresh();
          }}
        />
      )}
      {mayRead && editing !== undefined && (
        <OpenedRole
          key={editing}
          name={editing}
          permissions={permissionList}
          permissionsReady={permissionsAnswer?.ok === true}
          onClose={() => setEditing(undefined)}
          onSaved={async (text) => {
            setMessage(text);
            setEditing(undefined);
            await refresh();
          }}
        />
      )}
      <p className="admin-feedback" role="status">
        {message}
      </p>
    </section>
  );
}

function OpenedRole({
  name,
  ...drawer
}: {
  name: string;
  permissions: PermissionDescriptor[];
  permissionsReady: boolean;
  onClose: () => void;
  onSaved: (message: string, name: string) => Promise<void>;
}): ReactElement {
  const text = useMessages(messages);
  const opened = useQuery({
    queryKey: ["roles", name],
    queryFn: () => fetchRole(name),
    staleTime: 0,
  });
  // A cached result may predate the last save. Wait for this read before
  // initializing the editable permission selection.
  if (!opened.isFetchedAfterMount) return <Note>{text.readingCatalog}</Note>;
  const answer = opened.data;
  if (opened.isError || !answer?.ok)
    return (
      <>
        <Note error>
          {answer && !answer.ok ? errorMessage(answer.error) : text.unavailable}
        </Note>
        <Button variant="quiet" onClick={() => void opened.refetch()}>
          {text.retry}
        </Button>
      </>
    );
  return <RoleDrawer existing={answer.value} {...drawer} />;
}

// A searchable permission picker: the catalog can be large, so a name filter
// narrows it rather than scrolling a long checkbox list.
function RoleDrawer({
  existing,
  permissions: catalog,
  permissionsReady,
  onClose,
  onSaved,
}: {
  existing?: RoleDescriptor;
  permissions: PermissionDescriptor[];
  permissionsReady: boolean;
  onClose: () => void;
  onSaved: (message: string, name: string) => Promise<void>;
}): ReactElement {
  const frame = useRef<HTMLDialogElement>(null);
  const [editing, setEditing] = useState(existing === undefined);
  const [name, setName] = useState(existing?.name ?? "");
  const [chosen, setChosen] = useState<string[]>(existing?.permissions ?? []);
  const [query, setQuery] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const text = useMessages(messages);
  const mayUpdate = useAllowed()("put-role") === true;
  const filtered = catalog.filter((one) =>
    `${one.name} ${one.description}`
      .toLowerCase()
      .includes(query.toLowerCase()),
  );
  const dirty =
    name !== (existing?.name ?? "") ||
    chosen.length !== (existing?.permissions.length ?? 0) ||
    chosen.some((one) => !(existing?.permissions ?? []).includes(one));

  async function submit(): Promise<void> {
    if (!mayUpdate || busy || existing?.builtin || !permissionsReady) return;
    if (name.trim() === "") {
      setError(text.nameRole);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      const answer = await putRole(name.trim(), chosen, existing === undefined);
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        return;
      }
      await onSaved(
        existing === undefined ? text.roleCreated(name) : text.roleSaved(name),
        name.trim(),
      );
      frame.current?.close();
    } finally {
      setBusy(false);
    }
  }

  return (
    <Drawer
      frame={frame}
      busy={busy}
      dirty={dirty}
      onClose={onClose}
      title={existing === undefined ? text.addARole : text.role(existing.name)}
    >
      {(!editing || !mayUpdate) && existing ? (
        <div className="drawer__b ds-detail iam-role-detail">
          <Properties
            columns={1}
            items={[
              { label: text.name, value: existing.name },
              {
                label: text.type,
                value: existing.builtin ? text.builtIn : text.custom,
              },
            ]}
          />
          <div className="fld">
            <label className="fld__k" htmlFor="role-permission-search">
              {text.findPermission}
            </label>
            <input
              id="role-permission-search"
              type="search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
            />
          </div>
          <h3>{text.permissionsCount(existing.permissions.length)}</h3>
          <ul className="ds-role-list iam-permission-list">
            {existing.permissions
              .filter((name) =>
                `${name} ${catalog.find((one) => one.name === name)?.description || ""}`
                  .toLowerCase()
                  .includes(query.toLowerCase()),
              )
              .map((name) => (
                <li key={name}>
                  <code>{name}</code>
                  {catalog.find((one) => one.name === name)?.description && (
                    <p>
                      {catalog.find((one) => one.name === name)?.description}
                    </p>
                  )}
                </li>
              ))}
          </ul>
          {mayUpdate && !existing.builtin && (
            <div className="admin-actions">
              <Button variant="primary" onClick={() => setEditing(true)}>
                {text.editRole}
              </Button>
            </div>
          )}
        </div>
      ) : (
        <form
          className="drawer__b"
          onSubmit={(event) => {
            event.preventDefault();
            void submit();
          }}
        >
          <fieldset disabled={busy}>
            {existing === undefined ? (
              <div className="fld">
                <label className="fld__k" htmlFor="role-name">
                  {text.name}
                </label>
                <input
                  id="role-name"
                  value={name}
                  required
                  autoFocus
                  spellCheck={false}
                  onChange={(event) => setName(event.target.value)}
                />
              </div>
            ) : (
              <div className="fld">
                <span className="fld__k">{text.name}</span>
                <p className="drawer__fixed">{existing.name}</p>
              </div>
            )}
            <div className="fld">
              <label className="fld__k" htmlFor="role-permission-search">
                {text.findPermission}
              </label>
              <input
                id="role-permission-search"
                type="search"
                value={query}
                onChange={(event) => setQuery(event.target.value)}
              />
            </div>
            {!permissionsReady && (
              <Note error>{text.permissionsUnavailable}</Note>
            )}
            <fieldset className="iam-group">
              <legend className="iam-group__k">
                {text.permissionsSelected(chosen.length)}
              </legend>
              <div className="iam-roles iam-roles--column">
                {filtered.map((permission) => (
                  <Checkbox
                    key={permission.name}
                    className="iam-tick"
                    disabled={existing?.builtin}
                    checked={chosen.includes(permission.name)}
                    onChange={(event) =>
                      setChosen(
                        event.target.checked
                          ? [...chosen, permission.name]
                          : chosen.filter((one) => one !== permission.name),
                      )
                    }
                    label={
                      <>
                        <span>
                          <code>{permission.name}</code> —{" "}
                          {permission.description}
                        </span>
                      </>
                    }
                  />
                ))}
                {filtered.length === 0 && (
                  <p className="iam-group__n">{text.noPermissionMatch}</p>
                )}
              </div>
            </fieldset>
            {error !== undefined && (
              <p className="iam-warn" role="alert">
                {error}
              </p>
            )}
            <div className="admin-actions">
              {!existing?.builtin && (
                <Button
                  variant="primary"
                  type="submit"
                  disabled={!permissionsReady}
                >
                  {busy
                    ? text.saving
                    : existing === undefined
                      ? text.createRole
                      : text.saveRole}
                </Button>
              )}
              <Button
                variant="outline"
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
      )}
    </Drawer>
  );
}

// Secret values are write-only in the operator API, so the drawer never fetches an
// existing value and editing means replacing it.
function SecretDrawer({
  replacing,
  onClose,
  onSaved,
}: {
  replacing?: string;
  onClose: () => void;
  onSaved: (text: string) => Promise<void>;
}): ReactElement {
  const frame = useRef<HTMLDialogElement>(null);
  const [key, setKey] = useState(replacing ?? "");
  const [value, setValue] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const dirty = key !== (replacing ?? "") || value !== "";
  const text = useMessages(messages);

  async function submit(): Promise<void> {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const answer = await putSecret(key, value, replacing === undefined);
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        return;
      }
      await onSaved(
        replacing === undefined
          ? text.secretSaved(key)
          : text.secretReplaced(key),
      );
      frame.current?.close();
    } finally {
      setBusy(false);
    }
  }

  return (
    <Drawer
      frame={frame}
      busy={busy}
      dirty={dirty}
      onClose={onClose}
      title={
        replacing === undefined ? text.addSecretTitle : text.replace(replacing)
      }
    >
      <form
        className="drawer__b"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <fieldset disabled={busy}>
          {replacing === undefined ? (
            <div className="fld">
              <label className="fld__k" htmlFor="secret-key">
                {text.name}
              </label>
              <input
                id="secret-key"
                value={key}
                required
                spellCheck={false}
                aria-describedby="secret-key-n"
                onChange={(event) => setKey(event.target.value)}
              />
              <span className="fld__n" id="secret-key-n">
                {text.secretNameHint}
              </span>
            </div>
          ) : (
            <div className="fld">
              <span className="fld__k">{text.name}</span>
              <p className="drawer__fixed">{replacing}</p>
              <span className="fld__n">{text.secretReplaceHint}</span>
            </div>
          )}
          <div className="fld">
            <label className="fld__k" htmlFor="secret-value">
              {replacing === undefined ? text.value : text.newValue}
            </label>
            <textarea
              id="secret-value"
              className="drawer__long"
              rows={6}
              value={value}
              required
              spellCheck={false}
              autoComplete="off"
              aria-describedby="secret-value-n"
              onChange={(event) => setValue(event.target.value)}
            />
            <span className="fld__n" id="secret-value-n">
              {text.valueHint}
            </span>
          </div>
          {error !== undefined && (
            <p className="iam-warn" role="alert">
              {error}
            </p>
          )}
          <div className="admin-actions">
            <Button variant="primary" type="submit">
              {busy
                ? text.saving
                : replacing === undefined
                  ? text.saveSecret
                  : text.replaceValue}
            </Button>
            <Button
              variant="outline"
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

function CredentialDetails({
  title,
  items,
  onClose,
  onEdit,
}: {
  title: string;
  items: { label: string; value: string }[];
  onClose: () => void;
  onEdit: () => void;
}): ReactElement {
  const text = useMessages(messages);
  return (
    <FormPanel
      open
      title={title}
      onClose={onClose}
      footer={<Button onClick={onEdit}>{text.edit}</Button>}
    >
      <Properties items={items} />
    </FormPanel>
  );
}

function Secrets(): ReactElement {
  const cache = useQueryClient();
  const [filter, setFilter] = useState("");
  const [order, setOrder] = useState<"asc" | "desc">("asc");
  const [selected, setSelected] = useState<{
    key: string;
    updatedAt: string;
  }>();
  const position = usePageCursor(`secrets:${filter}:${order}`);
  const answer = useApiQuery(
    ["secrets", position.cursor, position.limit, filter, order],
    () => secrets(position.cursor, position.limit, filter, order),
    () => false,
  );
  const secretList = answer?.ok ? answer.value : [];
  // undefined: no drawer. "" : adding. A name: replacing that secret's value.
  const [drawer, setDrawer] = useState<string>();
  const [yaml, setYaml] = useState(false);
  const [message, setMessage] = useState("");
  const [failure, setFailure] = useState("");
  const [busy, setBusy] = useState<string>();
  const text = useMessages(messages);

  async function refresh(): Promise<void> {
    await cache.invalidateQueries({ queryKey: ["secrets"] });
    await cache.invalidateQueries({ queryKey: ["secret-audit"] });
  }

  async function remove(name: string): Promise<void> {
    if (busy !== undefined) return;
    if (!window.confirm(text.deleteSecretConfirm(name))) return;
    setBusy(name);
    try {
      const answer = await deleteSecret(name);
      if (!answer.ok) {
        setFailure(errorMessage(answer.error));
        return;
      }
      setFailure("");
      setMessage(text.secretDeleted(name));
      await refresh();
    } finally {
      setBusy(undefined);
    }
  }

  if (yaml)
    return (
      <>
        <PageActions>
          <ModeSwitch yaml show={setYaml} />
        </PageActions>
        <ConfigurationSource subject="secrets" editable={false} />
      </>
    );
  return (
    <section
      className="admin-card admin-wide credential-list"
      aria-label={text.secrets}
    >
      <div className="admin-card__heading">
        <div>
          <p>{text.secretsIntro}</p>
        </div>
        <PageActions>
          <Button
            variant="quiet"
            type="button"
            onClick={() => {
              setDrawer("");
              setMessage("");
            }}
          >
            <Plus size={16} /> {text.addSecret}
          </Button>
          <ModeSwitch yaml={false} show={setYaml} />
        </PageActions>
      </div>
      <FilterTags
        fields={[{ key: "name", label: text.name, default: true }]}
        tags={filter ? [{ field: "name", value: filter }] : []}
        onChange={(tags) =>
          setFilter(tags.find((tag) => tag.field === "name")?.value ?? "")
        }
      />
      {answer === undefined && <Note>{text.loadingSecrets}</Note>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {failure !== "" && <Note error>{failure}</Note>}
      <Table
        caption={text.configuredSecrets}
        rows={secretList}
        rowKey={(secret) => secret.key}
        onRowActivate={setSelected}
        sort={{ field: "name", direction: order }}
        onSortChange={(sort) => setOrder(sort.direction)}
        columns={[
          {
            key: "name",
            header: text.name,
            sortable: true,
            cell: (secret) => (
              <button
                className="credential-name"
                onClick={() => setSelected(secret)}
              >
                {secret.key}
              </button>
            ),
          },
          {
            key: "updated",
            header: text.written,
            cell: (secret) => (
              <time dateTime={secret.updatedAt}>
                {formatDateTime(secret.updatedAt)}
              </time>
            ),
          },
        ]}
        rowActions={(secret) => (
          <Menu
            label={text.actionsFor(secret.key)}
            items={[
              {
                key: "edit",
                label: text.editItem(secret.key),
                disabled: busy !== undefined,
                onSelect: () => {
                  setDrawer(secret.key);
                  setMessage("");
                },
              },
              {
                key: "remove",
                label:
                  busy === secret.key
                    ? text.removing
                    : text.removeItem(secret.key),
                danger: true,
                disabled: busy !== undefined,
                onSelect: () => void remove(secret.key),
              },
            ]}
          />
        )}
        empty={
          answer?.ok
            ? filter
              ? text.noMatchingSecrets
              : text.noSecrets
            : undefined
        }
      />
      <Pagination
        position={position}
        next={
          answer?.ok && answer.value.length === position.limit
            ? answer.value.at(-1)?.key
            : undefined
        }
        label={text.secretPages}
      />
      {selected && (
        <CredentialDetails
          title={selected.key}
          items={[
            { label: text.name, value: selected.key },
            { label: text.updated, value: formatDateTime(selected.updatedAt) },
            { label: text.value, value: text.writeOnly },
          ]}
          onClose={() => setSelected(undefined)}
          onEdit={() => {
            setDrawer(selected.key);
            setSelected(undefined);
          }}
        />
      )}
      {drawer !== undefined && (
        <SecretDrawer
          key={drawer}
          replacing={drawer === "" ? undefined : drawer}
          onClose={() => setDrawer(undefined)}
          onSaved={async (text) => {
            setFailure("");
            setMessage(text);
            await refresh();
          }}
        />
      )}
      <p className="admin-feedback" role="status">
        {message}
      </p>
    </section>
  );
}

function SecretAudit(): ReactElement {
  const [tags, setTags] = useState<FilterTag[]>([]);
  const [order, setOrder] = useState<"asc" | "desc">("desc");
  const text = useMessages(messages);
  const auditActions: Record<string, string> = useMessages(auditActionNames);
  const filters = {
    resource: tags.find((t) => t.field === "resource")?.value,
    actor: tags.find((t) => t.field === "actor")?.value,
    operation: tags.find((t) => t.field === "operation")?.value,
    order,
  };
  const position = usePageCursor(JSON.stringify(filters), 20);
  const audit = useApiQuery(
    ["secret-audit", position.limit, position.cursor, filters],
    () => secretAudit(position.cursor, position.limit + 1, filters),
    () => false,
  );
  const entries = audit?.ok ? audit.value.slice(0, position.limit) : [];
  const next =
    audit?.ok && audit.value.length > position.limit
      ? String(entries.at(-1)!.id)
      : undefined;
  return (
    <section
      className="admin-card admin-wide credential-list credential-audit"
      aria-label={text.credentialAudit}
    >
      <FilterTags
        fields={[
          { key: "resource", label: text.resource, default: true },
          { key: "actor", label: text.account },
          {
            key: "operation",
            label: text.action,
            options: Object.entries(auditActions).map(([value, label]) => ({
              value,
              label,
            })),
          },
        ]}
        tags={tags}
        onChange={setTags}
      />
      {audit === undefined && <Note>{text.readingAudit}</Note>}
      {audit !== undefined && !audit.ok && (
        <Note error>{errorMessage(audit.error)}</Note>
      )}
      <Table
        caption={text.credentialOperations}
        rows={entries}
        rowKey={(entry) => String(entry.id)}
        sort={{ field: "when", direction: order }}
        onSortChange={(sort) => setOrder(sort.direction)}
        columns={[
          {
            key: "resource",
            header: text.resource,
            cell: (entry) => (
              <span className="iam-audit__resource">{entry.key}</span>
            ),
          },
          {
            key: "action",
            header: text.action,
            cell: (entry) => auditActions[entry.operation] ?? entry.operation,
          },
          {
            key: "account",
            header: text.account,
            cell: (entry) => entry.actor,
          },
          {
            key: "when",
            sortable: true,
            header: text.when,
            cell: (entry) => (
              <time dateTime={entry.at}>{formatDateTime(entry.at)}</time>
            ),
          },
        ]}
        empty={audit?.ok ? text.noOperations : undefined}
      />
      <Pagination
        position={position}
        next={next}
        label={text.auditPages}
        rowCount={entries.length}
      />
    </section>
  );
}

// PUT carries the account and the password together, and no route returns a
// password, so changing an entry means typing the password again.
function RegistryDrawer({
  host,
  username,
  onClose,
  onSaved,
}: {
  host?: string;
  username?: string;
  onClose: () => void;
  onSaved: (text: string) => Promise<void>;
}): ReactElement {
  const frame = useRef<HTMLDialogElement>(null);
  const [name, setName] = useState(host ?? "");
  const [account, setAccount] = useState(username ?? "");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const dirty =
    name !== (host ?? "") || account !== (username ?? "") || password !== "";
  const text = useMessages(messages);

  async function submit(): Promise<void> {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const answer = await putRegistry(
        name,
        account,
        password,
        host === undefined,
      );
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        return;
      }
      await onSaved(
        host === undefined
          ? text.registrySaved(name)
          : text.registryReplaced(name),
      );
      frame.current?.close();
    } finally {
      setBusy(false);
    }
  }

  return (
    <Drawer
      frame={frame}
      busy={busy}
      dirty={dirty}
      onClose={onClose}
      title={host === undefined ? text.addRegistryTitle : text.editItem(host)}
    >
      <form
        className="drawer__b"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <fieldset disabled={busy}>
          {host === undefined ? (
            <div className="fld">
              <label className="fld__k" htmlFor="registry-host">
                {text.host}
              </label>
              <input
                id="registry-host"
                value={name}
                required
                spellCheck={false}
                aria-describedby="registry-host-n"
                onChange={(event) => setName(event.target.value)}
              />
              <span className="fld__n" id="registry-host-n">
                {text.hostHint}
              </span>
            </div>
          ) : (
            <div className="fld">
              <span className="fld__k">{text.host}</span>
              <p className="drawer__fixed">{host}</p>
              <span className="fld__n">{text.hostFixed}</span>
            </div>
          )}
          <div className="fld">
            <label className="fld__k" htmlFor="registry-username">
              {text.account}
            </label>
            <input
              id="registry-username"
              value={account}
              required
              autoComplete="off"
              spellCheck={false}
              onChange={(event) => setAccount(event.target.value)}
            />
          </div>
          <div className="fld">
            <label className="fld__k" htmlFor="registry-password">
              {host === undefined
                ? text.registryPassword
                : text.newRegistryPassword}
            </label>
            <textarea
              id="registry-password"
              className="drawer__long"
              rows={4}
              value={password}
              required
              spellCheck={false}
              autoComplete="off"
              aria-describedby="registry-password-n"
              onChange={(event) => setPassword(event.target.value)}
            />
            <span className="fld__n" id="registry-password-n">
              {text.passwordKindHint}
            </span>
          </div>
          {error !== undefined && (
            <p className="iam-warn" role="alert">
              {error}
            </p>
          )}
          <div className="admin-actions">
            <Button variant="primary" type="submit">
              {busy ? text.saving : text.saveRegistry}
            </Button>
            <Button
              variant="outline"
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

// Registry permissions govern access; the operator API never returns a password.
function Registries(): ReactElement {
  const cache = useQueryClient();
  const [filter, setFilter] = useState("");
  const [order, setOrder] = useState<"asc" | "desc">("asc");
  const [selected, setSelected] = useState<{
    host: string;
    username: string;
    updatedAt: string;
  }>();
  const position = usePageCursor(`registries:${filter}:${order}`);
  const answer = useApiQuery(
    ["registries", position.cursor, position.limit, filter, order],
    () => registries(position.cursor, position.limit, filter, order),
    () => false,
  );
  const registryList = answer?.ok ? answer.value : [];
  const [yaml, setYaml] = useState(false);
  // undefined: no drawer. null: adding. An entry: editing that host.
  const [drawer, setDrawer] = useState<{
    host: string;
    username: string;
  } | null>();
  const [message, setMessage] = useState("");
  const [failure, setFailure] = useState("");
  const [busy, setBusy] = useState<string>();
  const text = useMessages(messages);

  async function refresh(): Promise<void> {
    await cache.invalidateQueries({ queryKey: ["registries"] });
    await cache.invalidateQueries({ queryKey: ["secret-audit"] });
  }

  async function remove(name: string): Promise<void> {
    if (busy !== undefined) return;
    if (!window.confirm(text.removeRegistryConfirm(name))) return;
    setBusy(name);
    try {
      const answer = await deleteRegistry(name);
      if (!answer.ok) {
        setFailure(errorMessage(answer.error));
        return;
      }
      setFailure("");
      setMessage(text.registryRemoved(name));
      await refresh();
    } finally {
      setBusy(undefined);
    }
  }

  if (yaml)
    return (
      <>
        <PageActions>
          <ModeSwitch yaml show={setYaml} />
        </PageActions>
        <ConfigurationSource subject="registries" editable={false} />
      </>
    );
  return (
    <section
      className="admin-card admin-wide credential-list"
      aria-label={text.registries}
    >
      <div className="admin-card__heading">
        <div>
          <p>{text.registriesIntro}</p>
        </div>
        <PageActions>
          <Button
            variant="quiet"
            type="button"
            onClick={() => {
              setDrawer(null);
              setMessage("");
            }}
          >
            <Plus size={16} /> {text.addRegistry}
          </Button>
          <ModeSwitch yaml={false} show={setYaml} />
        </PageActions>
      </div>
      <FilterTags
        fields={[{ key: "host", label: text.host, default: true }]}
        tags={filter ? [{ field: "host", value: filter }] : []}
        onChange={(tags) =>
          setFilter(tags.find((tag) => tag.field === "host")?.value ?? "")
        }
      />
      {answer === undefined && <Note>{text.loadingRegistries}</Note>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {failure !== "" && <Note error>{failure}</Note>}
      <Table
        caption={text.configuredRegistries}
        rows={registryList}
        rowKey={(registry) => registry.host}
        onRowActivate={setSelected}
        sort={{ field: "host", direction: order }}
        onSortChange={(sort) => setOrder(sort.direction)}
        columns={[
          {
            key: "host",
            header: text.host,
            sortable: true,
            cell: (registry) => (
              <button
                className="credential-name"
                onClick={() => setSelected(registry)}
              >
                {registry.host}
              </button>
            ),
          },
          {
            key: "account",
            header: text.account,
            cell: (registry) => registry.username,
          },
          {
            key: "updated",
            header: text.written,
            cell: (registry) => (
              <time dateTime={registry.updatedAt}>
                {formatDateTime(registry.updatedAt)}
              </time>
            ),
          },
        ]}
        rowActions={(registry) => (
          <Menu
            label={text.actionsFor(registry.host)}
            items={[
              {
                key: "edit",
                label: text.editItem(registry.host),
                disabled: busy !== undefined,
                onSelect: () => {
                  setDrawer({
                    host: registry.host,
                    username: registry.username,
                  });
                  setMessage("");
                },
              },
              {
                key: "remove",
                label:
                  busy === registry.host
                    ? text.removing
                    : text.removeItem(registry.host),
                danger: true,
                disabled: busy !== undefined,
                onSelect: () => void remove(registry.host),
              },
            ]}
          />
        )}
        empty={
          answer?.ok
            ? filter
              ? text.noMatchingRegistries
              : text.noRegistries
            : undefined
        }
      />
      <Pagination
        position={position}
        next={
          answer?.ok && answer.value.length === position.limit
            ? answer.value.at(-1)?.host
            : undefined
        }
        label={text.registryPages}
      />
      {selected && (
        <CredentialDetails
          title={selected.host}
          items={[
            { label: text.host, value: selected.host },
            { label: text.account, value: selected.username },
            { label: text.updated, value: formatDateTime(selected.updatedAt) },
            { label: text.password, value: text.writeOnly },
          ]}
          onClose={() => setSelected(undefined)}
          onEdit={() => {
            setDrawer({ host: selected.host, username: selected.username });
            setSelected(undefined);
          }}
        />
      )}
      {drawer !== undefined && (
        <RegistryDrawer
          key={drawer?.host ?? ""}
          host={drawer?.host}
          username={drawer?.username}
          onClose={() => setDrawer(undefined)}
          onSaved={async (text) => {
            setFailure("");
            setMessage(text);
            await refresh();
          }}
        />
      )}
      <p className="admin-feedback" role="status">
        {message}
      </p>
    </section>
  );
}

// Retired signing keys verify existing tokens until they are removed. This
// belongs to the installation's configuration, not to account administration.
export function SigningKeys(): ReactElement {
  const cache = useQueryClient();
  const position = usePageCursor("signingKeys");
  const answer = useApiQuery(
    ["signingKeys", position.cursor, position.limit],
    () => signingKeys(position.cursor, position.limit),
    () => false,
  );
  const keyList = answer?.ok ? answer.value : [];
  const [message, setMessage] = useState("");
  const [failure, setFailure] = useState("");
  const [busy, setBusy] = useState<string>();
  const text = useMessages(messages);

  async function refresh(): Promise<void> {
    await cache.invalidateQueries({ queryKey: ["signingKeys"] });
  }

  async function rotate(): Promise<void> {
    if (busy !== undefined) return;
    if (!window.confirm(text.rotateConfirm)) return;
    setBusy("rotate");
    try {
      const answer = await rotateSigningKey();
      if (!answer.ok) {
        setFailure(errorMessage(answer.error));
        return;
      }
      setFailure("");
      setMessage(text.nowActive(answer.value.id));
      await refresh();
    } finally {
      setBusy(undefined);
    }
  }

  async function remove(id: string): Promise<void> {
    if (busy !== undefined) return;
    if (!window.confirm(text.deleteKeyConfirm(id))) return;
    setBusy(id);
    try {
      const answer = await deleteSigningKey(id);
      if (!answer.ok) {
        setFailure(errorMessage(answer.error));
        return;
      }
      setFailure("");
      setMessage(text.wasDeleted(id));
      await refresh();
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <section className="admin-card" aria-label={text.signingKeys}>
      <div className="admin-card__heading">
        <div>
          <h2>{text.signingKeys}</h2>
          <p>{text.signingIntro}</p>
        </div>
        <Button
          variant="outline"
          type="button"
          disabled={busy !== undefined}
          onClick={() => void rotate()}
        >
          {busy === "rotate" ? text.rotating : text.rotate}
        </Button>
      </div>
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {failure !== "" && <Note error>{failure}</Note>}
      <ul className="admin-permissions" aria-label={text.configuredSigningKeys}>
        {keyList.map((key) => (
          <li key={key.id}>
            <span>
              {key.id}
              <small>
                {key.active ? text.active : text.retired} ·{" "}
                {text.created(formatDateTime(key.createdAt))}
              </small>
            </span>
            <Button
              variant="danger"
              type="button"
              disabled={key.active || busy !== undefined}
              aria-label={text.deleteItem(key.id)}
              onClick={() => void remove(key.id)}
            >
              {busy === key.id ? text.deleting : text.delete}
            </Button>
          </li>
        ))}
        {answer?.ok && keyList.length === 0 && (
          <li>
            <span>{text.noSigningKeys}</span>
          </li>
        )}
      </ul>
      <Pagination
        position={position}
        next={
          answer?.ok && answer.value.length === position.limit
            ? answer.value.at(-1)?.id
            : undefined
        }
        label={text.signingKeyPages}
      />
      <p className="admin-feedback" role="status">
        {message}
      </p>
    </section>
  );
}

export function WorkloadIdentity(): ReactElement {
  const answer = useApiQuery(
    ["workload-discovery"],
    workloadDiscovery,
    () => false,
  );
  const text = useMessages(messages);
  return (
    <section className="admin-card" aria-labelledby="workload-identity-title">
      <h2 id="workload-identity-title">{text.workloadIdentity}</h2>
      <p>{text.workloadIntro}</p>
      {answer === undefined && <Note>{text.readingDiscovery}</Note>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {answer?.ok && (
        <dl className="kv">
          <dt>{text.issuer}</dt>
          <dd>
            <code>{answer.value.issuer}</code>
          </dd>
          <dt>{text.discoveryDocument}</dt>
          <dd>
            <code>
              {answer.value.issuer.replace(/\/$/, "")}
              /.well-known/openid-configuration
            </code>
          </dd>
          <dt>{text.jwks}</dt>
          <dd>
            <code>{answer.value.jwks_uri}</code>
          </dd>
        </dl>
      )}
    </section>
  );
}

const messages = defineMessages({
  en: {
    users: "Users",
    addUser: "Add user",
    userAccounts: "User accounts",
    userIntro: "Accounts that sign in with an identifier and a password.",
    serviceAccounts: "Service accounts",
    addServiceAccount: "Add service account",
    serviceAccountList: "Service account list",
    serviceAccountIntro:
      "Accounts that authenticate with an Ed25519 key, for the CLI and automation.",
    name: "Name",
    searchName: "Search name…",
    removeAccountConfirm: (id: string) =>
      `Remove ${id}? Its sessions, and any keys it holds, stop working.`,
    accountRemoved: (id: string) => `Account ${id} removed.`,
    actionsFor: (name: string) => `Actions for ${name}`,
    viewItem: (name: string) => `View ${name}`,
    editItem: (name: string) => `Edit ${name}`,
    removeItem: (name: string) => `Remove ${name}`,
    deleteItem: (name: string) => `Delete ${name}`,
    identifier: "Identifier",
    roles: "Roles",
    noRoles: "No roles",
    signIn: "Sign-in",
    password: "Password",
    ed25519Key: "Ed25519 key",
    backTo: (label: string) => `← Back to ${label.toLowerCase()}`,
    readingAccounts: "Reading the accounts.",
    accountAdded: (id: string) => `Account ${id} added.`,
    accountTitle: (id: string) => `Account ${id}`,
    filters: (label: string) => `${label} filters`,
    rolesList: (roles: string) => `Roles: ${roles}`,
    noMatchingAccounts: "No accounts match this filter.",
    noAccounts: "No accounts configured.",
    user: "User",
    pages: (label: string) => `${label} pages`,
    username: "Username",
    idHint: "The sign-in identifier. It cannot be changed afterwards.",
    passwordHint: "Used to sign in to this interface.",
    creating: "Creating…",
    createAccount: "Create account",
    cancel: "Cancel",
    accountSaved: (id: string) =>
      `Account ${id} saved. Its sessions were revoked.`,
    accountUpdated: (id: string) => `Account ${id} updated.`,
    rolesLine: (roles: string) => `Roles: ${roles}.`,
    noRole: "No role",
    manageRoles: "Manage roles in IAM",
    enabled: "Enabled",
    saveAccount: "Save account",
    newPassword: "New password",
    passwordRevokes: "Changing the password revokes this account's sessions.",
    saving: "Saving…",
    applyChanges: "Apply changes",
    sessions: "Sessions",
    loadingSessions: "Loading sessions…",
    sessionsOf: (id: string) => `Sessions of ${id}`,
    ends: (date: string) => `ends ${date}`,
    revoking: "Revoking…",
    revoke: "Revoke",
    noSessions: "No active sessions.",
    sessionPages: "Session pages",
    publicId: "Public ID",
    unavailable: "Unavailable",
    jwks: "Public key set (JWKS)",
    addressUnavailable: "Public address unavailable",
    downloaded:
      "Credentials downloaded. Keep this file: the private key cannot be retrieved again.",
    removeKeyConfirm: (key: string) =>
      `Remove key ${key}? Access obtained through it stops.`,
    keyRemoved: (key: string) => `Key ${key} removed.`,
    keys: "Keys",
    loadingKeys: "Loading keys…",
    keysOf: (id: string) => `Keys of ${id}`,
    removeKey: (key: string) => `Remove key ${key}`,
    removing: "Removing…",
    remove: "Remove",
    noKeys: "No keys registered.",
    keyPages: "Service key pages",
    generating: "Generating…",
    generateKey: "Generate a key",
    deleteRoleConfirm: (name: string) =>
      `Delete the role ${name}? Remove its IAM assignments first.`,
    roleDeleted: (name: string) => `Role ${name} deleted.`,
    addRole: "Add role",
    retry: "Retry",
    readingCatalog: "Reading the role and permission catalog.",
    openRole: (name: string) => `Open role ${name}`,
    type: "Type",
    builtIn: "Built-in",
    custom: "Custom",
    permissions: "Permissions",
    view: "View",
    deleteRole: "Delete role",
    noRolesConfigured: "No roles configured.",
    nameRole: "Name the role.",
    roleCreated: (name: string) => `Role ${name} created.`,
    roleSaved: (name: string) => `Role ${name} saved.`,
    addARole: "Add a role",
    role: (name: string) => `Role ${name}`,
    findPermission: "Find a permission",
    permissionsCount: (count: number) => `Permissions (${count})`,
    editRole: "Edit role",
    permissionsUnavailable:
      "Permissions are unavailable. Close this form and retry once the catalog has loaded.",
    permissionsSelected: (count: number) => `Permissions (${count} selected)`,
    noPermissionMatch: "No permission matches this search.",
    createRole: "Create role",
    saveRole: "Save role",
    secretSaved: (key: string) => `Secret ${key} saved.`,
    secretReplaced: (key: string) => `Secret ${key} replaced.`,
    addSecretTitle: "Add a secret",
    replace: (name: string) => `Replace ${name}`,
    secretNameHint:
      "Used by jobs and hooks. An existing name replaces its value.",
    secretReplaceHint: "Saving replaces the value used by jobs and hooks.",
    value: "Value",
    newValue: "New value",
    valueHint: "Supports multiline values, including certificates and JSON.",
    saveSecret: "Save secret",
    replaceValue: "Replace value",
    edit: "Edit",
    deleteSecretConfirm: (name: string) =>
      `Delete secret ${name}? Jobs and hooks that reference it will fail.`,
    secretDeleted: (name: string) => `Secret ${name} deleted.`,
    secrets: "Secrets",
    secretsIntro:
      "Named secrets available to jobs and hooks. Values cannot be read back, so an existing secret is changed by replacing its value.",
    addSecret: "Add secret",
    loadingSecrets: "Loading secrets…",
    configuredSecrets: "Configured secrets",
    written: "Written",
    noMatchingSecrets: "No matching secrets.",
    noSecrets: "No secrets configured.",
    secretPages: "Secret pages",
    updated: "Updated",
    writeOnly: "Write-only",
    credentialAudit: "Credential audit",
    resource: "Resource",
    action: "Action",
    readingAudit: "Reading the audit.",
    credentialOperations: "Credential operations",
    when: "When",
    noOperations: "No credential operations on this page.",
    auditPages: "Credential audit pages",
    registrySaved: (name: string) => `Registry ${name} saved.`,
    registryReplaced: (name: string) => `Registry ${name} replaced.`,
    addRegistryTitle: "Add registry credentials",
    host: "Host",
    hostHint:
      "For example: registry.example, registry.example:5000 or docker.io.",
    hostFixed:
      "The host cannot be changed here. Add a second entry for another host.",
    account: "Account",
    registryPassword: "Registry password",
    newRegistryPassword: "New registry password",
    passwordKindHint:
      "Password, access token or JSON key. Required again when editing.",
    saveRegistry: "Save registry",
    removeRegistryConfirm: (name: string) =>
      `Remove ${name}? Its images are then pulled anonymously, and private ones fail.`,
    registryRemoved: (name: string) => `Registry ${name} removed.`,
    registries: "Registries",
    registriesIntro:
      "Credentials used to pull job images. Images from a host without one are pulled anonymously. Passwords cannot be read back.",
    addRegistry: "Add registry",
    loadingRegistries: "Loading registries…",
    configuredRegistries: "Configured registries",
    noMatchingRegistries: "No matching registries.",
    noRegistries: "No registry credentials configured.",
    registryPages: "Registry pages",
    rotateConfirm:
      "Rotate the signing key? New job tokens are signed with the new key; the current one is retired and still verifies the tokens it signed.",
    nowActive: (id: string) => `${id} is now the active key.`,
    deleteKeyConfirm: (id: string) =>
      `Delete ${id}? Job tokens it signed can no longer be verified.`,
    wasDeleted: (id: string) => `${id} was deleted.`,
    signingKeys: "Signing keys",
    signingIntro:
      "Keys used to sign job tokens. A retired key still verifies the tokens it signed until it is deleted.",
    rotating: "Rotating…",
    rotate: "Rotate",
    configuredSigningKeys: "Configured signing keys",
    active: "active",
    retired: "retired",
    created: (date: string) => `created ${date}`,
    deleting: "Deleting…",
    delete: "Delete",
    noSigningKeys: "No signing keys configured.",
    signingKeyPages: "Signing key pages",
    workloadIdentity: "Workload identity",
    workloadIntro:
      "Use these public addresses to verify job identity tokens in another service.",
    readingDiscovery: "Reading identity discovery metadata.",
    issuer: "Issuer",
    discoveryDocument: "Discovery document",
  },
  fr: {
    users: "Utilisateurs",
    addUser: "Ajouter un utilisateur",
    userAccounts: "Comptes utilisateurs",
    userIntro:
      "Comptes qui se connectent avec un identifiant et un mot de passe.",
    serviceAccounts: "Comptes de service",
    addServiceAccount: "Ajouter un compte de service",
    serviceAccountList: "Liste des comptes de service",
    serviceAccountIntro:
      "Comptes qui s'authentifient avec une clé Ed25519, pour la CLI et l'automatisation.",
    name: "Nom",
    searchName: "Rechercher un nom…",
    removeAccountConfirm: (id) =>
      `Supprimer ${id} ? Ses sessions et les clés qu'il détient cessent de fonctionner.`,
    accountRemoved: (id) => `Compte ${id} supprimé.`,
    actionsFor: (name) => `Actions pour ${name}`,
    viewItem: (name) => `Afficher ${name}`,
    editItem: (name) => `Modifier ${name}`,
    removeItem: (name) => `Supprimer ${name}`,
    deleteItem: (name) => `Supprimer ${name}`,
    identifier: "Identifiant",
    roles: "Rôles",
    noRoles: "Aucun rôle",
    signIn: "Connexion",
    password: "Mot de passe",
    ed25519Key: "Clé Ed25519",
    backTo: (label) => `← Retour aux ${label.toLowerCase()}`,
    readingAccounts: "Lecture des comptes.",
    accountAdded: (id) => `Compte ${id} ajouté.`,
    accountTitle: (id) => `Compte ${id}`,
    filters: (label) => `Filtres des ${label.toLowerCase()}`,
    rolesList: (roles) => `Rôles : ${roles}`,
    noMatchingAccounts: "Aucun compte ne correspond à ce filtre.",
    noAccounts: "Aucun compte configuré.",
    user: "Utilisateur",
    pages: (label) => `Pages des ${label.toLowerCase()}`,
    username: "Nom d'utilisateur",
    idHint: "L'identifiant de connexion. Il ne pourra plus être modifié.",
    passwordHint: "Sert à se connecter à cette interface.",
    creating: "Création…",
    createAccount: "Créer le compte",
    cancel: "Annuler",
    accountSaved: (id) =>
      `Compte ${id} enregistré. Ses sessions ont été révoquées.`,
    accountUpdated: (id) => `Compte ${id} mis à jour.`,
    rolesLine: (roles) => `Rôles : ${roles}.`,
    noRole: "Aucun rôle",
    manageRoles: "Gérer les rôles dans IAM",
    enabled: "Activé",
    saveAccount: "Enregistrer le compte",
    newPassword: "Nouveau mot de passe",
    passwordRevokes:
      "Changer le mot de passe révoque les sessions de ce compte.",
    saving: "Enregistrement…",
    applyChanges: "Appliquer les modifications",
    sessions: "Sessions",
    loadingSessions: "Chargement des sessions…",
    sessionsOf: (id) => `Sessions de ${id}`,
    ends: (date) => `expire le ${date}`,
    revoking: "Révocation…",
    revoke: "Révoquer",
    noSessions: "Aucune session active.",
    sessionPages: "Pages des sessions",
    publicId: "ID public",
    unavailable: "Indisponible",
    jwks: "Jeu de clés publiques (JWKS)",
    addressUnavailable: "Adresse publique indisponible",
    downloaded:
      "Identifiants téléchargés. Conservez ce fichier : la clé privée ne pourra plus être récupérée.",
    removeKeyConfirm: (key) =>
      `Supprimer la clé ${key} ? L'accès obtenu grâce à elle cesse.`,
    keyRemoved: (key) => `Clé ${key} supprimée.`,
    keys: "Clés",
    loadingKeys: "Chargement des clés…",
    keysOf: (id) => `Clés de ${id}`,
    removeKey: (key) => `Supprimer la clé ${key}`,
    removing: "Suppression…",
    remove: "Supprimer",
    noKeys: "Aucune clé enregistrée.",
    keyPages: "Pages des clés de service",
    generating: "Génération…",
    generateKey: "Générer une clé",
    deleteRoleConfirm: (name) =>
      `Supprimer le rôle ${name} ? Retirez d'abord ses attributions IAM.`,
    roleDeleted: (name) => `Rôle ${name} supprimé.`,
    addRole: "Ajouter un rôle",
    retry: "Réessayer",
    readingCatalog: "Lecture du catalogue des rôles et des permissions.",
    openRole: (name) => `Ouvrir le rôle ${name}`,
    type: "Type",
    builtIn: "Intégré",
    custom: "Personnalisé",
    permissions: "Permissions",
    view: "Afficher",
    deleteRole: "Supprimer le rôle",
    noRolesConfigured: "Aucun rôle configuré.",
    nameRole: "Nommez le rôle.",
    roleCreated: (name) => `Rôle ${name} créé.`,
    roleSaved: (name) => `Rôle ${name} enregistré.`,
    addARole: "Ajouter un rôle",
    role: (name) => `Rôle ${name}`,
    findPermission: "Rechercher une permission",
    permissionsCount: (count) => `Permissions (${count})`,
    editRole: "Modifier le rôle",
    permissionsUnavailable:
      "Les permissions sont indisponibles. Fermez ce formulaire et réessayez une fois le catalogue chargé.",
    permissionsSelected: (count) =>
      count <= 1
        ? `Permissions (${count} sélectionnée)`
        : `Permissions (${count} sélectionnées)`,
    noPermissionMatch: "Aucune permission ne correspond à cette recherche.",
    createRole: "Créer le rôle",
    saveRole: "Enregistrer le rôle",
    secretSaved: (key) => `Secret ${key} enregistré.`,
    secretReplaced: (key) => `Secret ${key} remplacé.`,
    addSecretTitle: "Ajouter un secret",
    replace: (name) => `Remplacer ${name}`,
    secretNameHint:
      "Utilisé par les jobs et les hooks. Un nom existant remplace sa valeur.",
    secretReplaceHint:
      "L'enregistrement remplace la valeur utilisée par les jobs et les hooks.",
    value: "Valeur",
    newValue: "Nouvelle valeur",
    valueHint:
      "Accepte les valeurs sur plusieurs lignes, y compris les certificats et le JSON.",
    saveSecret: "Enregistrer le secret",
    replaceValue: "Remplacer la valeur",
    edit: "Modifier",
    deleteSecretConfirm: (name) =>
      `Supprimer le secret ${name} ? Les jobs et les hooks qui y font référence échoueront.`,
    secretDeleted: (name) => `Secret ${name} supprimé.`,
    secrets: "Secrets",
    secretsIntro:
      "Secrets nommés disponibles pour les jobs et les hooks. Les valeurs ne peuvent pas être relues : un secret existant se modifie en remplaçant sa valeur.",
    addSecret: "Ajouter un secret",
    loadingSecrets: "Chargement des secrets…",
    configuredSecrets: "Secrets configurés",
    written: "Écrit le",
    noMatchingSecrets: "Aucun secret correspondant.",
    noSecrets: "Aucun secret configuré.",
    secretPages: "Pages des secrets",
    updated: "Mis à jour",
    writeOnly: "Écriture seule",
    credentialAudit: "Audit des identifiants",
    resource: "Ressource",
    action: "Action",
    readingAudit: "Lecture de l'audit.",
    credentialOperations: "Opérations sur les identifiants",
    when: "Date",
    noOperations: "Aucune opération sur les identifiants sur cette page.",
    auditPages: "Pages de l'audit des identifiants",
    registrySaved: (name) => `Registre ${name} enregistré.`,
    registryReplaced: (name) => `Registre ${name} remplacé.`,
    addRegistryTitle: "Ajouter des identifiants de registre",
    host: "Hôte",
    hostHint:
      "Par exemple : registry.example, registry.example:5000 ou docker.io.",
    hostFixed:
      "L'hôte ne peut pas être modifié ici. Ajoutez une deuxième entrée pour un autre hôte.",
    account: "Compte",
    registryPassword: "Mot de passe du registre",
    newRegistryPassword: "Nouveau mot de passe du registre",
    passwordKindHint:
      "Mot de passe, token d'accès ou clé JSON. Requis à nouveau lors d'une modification.",
    saveRegistry: "Enregistrer le registre",
    removeRegistryConfirm: (name) =>
      `Supprimer ${name} ? Ses images sont alors récupérées anonymement et le téléchargement des images privées échoue.`,
    registryRemoved: (name) => `Registre ${name} supprimé.`,
    registries: "Registres",
    registriesIntro:
      "Identifiants utilisés pour récupérer les images des jobs. Les images d'un hôte sans identifiants sont récupérées anonymement. Les mots de passe ne peuvent pas être relus.",
    addRegistry: "Ajouter un registre",
    loadingRegistries: "Chargement des registres…",
    configuredRegistries: "Registres configurés",
    noMatchingRegistries: "Aucun registre correspondant.",
    noRegistries: "Aucun identifiant de registre configuré.",
    registryPages: "Pages des registres",
    rotateConfirm:
      "Renouveler la clé de signature ? Les nouveaux tokens de job sont signés avec la nouvelle clé ; la clé actuelle est retirée et vérifie toujours les tokens qu'elle a signés.",
    nowActive: (id) => `${id} est désormais la clé active.`,
    deleteKeyConfirm: (id) =>
      `Supprimer ${id} ? Les tokens de job qu'elle a signés ne pourront plus être vérifiés.`,
    wasDeleted: (id) => `${id} a été supprimée.`,
    signingKeys: "Clés de signature",
    signingIntro:
      "Clés utilisées pour signer les tokens de job. Une clé retirée vérifie toujours les tokens qu'elle a signés jusqu'à sa suppression.",
    rotating: "Renouvellement…",
    rotate: "Renouveler",
    configuredSigningKeys: "Clés de signature configurées",
    active: "active",
    retired: "retirée",
    created: (date) => `créée le ${date}`,
    deleting: "Suppression…",
    delete: "Supprimer",
    noSigningKeys: "Aucune clé de signature configurée.",
    signingKeyPages: "Pages des clés de signature",
    workloadIdentity: "Identité de workload",
    workloadIntro:
      "Utilisez ces adresses publiques pour vérifier les tokens d'identité des jobs dans un autre service.",
    readingDiscovery: "Lecture des métadonnées de découverte d'identité.",
    issuer: "Émetteur",
    discoveryDocument: "Document de découverte",
  },
});

const auditActionNames = defineMessages({
  en: {
    "secret.put": "Secret saved",
    "secret.delete": "Secret deleted",
    "registry.put": "Registry credentials saved",
    "registry.delete": "Registry credentials removed",
    "signing-key.rotate": "Signing key rotated",
    "signing-key.delete": "Signing key deleted",
    "workload-key.rotate": "Workload key rotated",
    "workload-key.delete": "Workload key deleted",
    "workload-key.force-delete": "Workload key force-deleted",
  },
  fr: {
    "secret.put": "Secret enregistré",
    "secret.delete": "Secret supprimé",
    "registry.put": "Identifiants de registre enregistrés",
    "registry.delete": "Identifiants de registre supprimés",
    "signing-key.rotate": "Clé de signature renouvelée",
    "signing-key.delete": "Clé de signature supprimée",
    "workload-key.rotate": "Clé de workload renouvelée",
    "workload-key.delete": "Clé de workload supprimée",
    "workload-key.force-delete": "Clé de workload supprimée de force",
  },
});
