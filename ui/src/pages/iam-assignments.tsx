import { useAllowed } from "../shell/permissions";
import { Properties } from "../../../design-system/src/components/Properties";
import { Table } from "../../../design-system/src/components/Table";
import { Link } from "@tanstack/react-router";
import { Menu } from "../../../design-system/src/components/Menu";
import { PageActions } from "../shell/actions";
import { Button } from "../../../design-system/src/components/Button";
import { useQueryClient } from "@tanstack/react-query";
import type { ReactElement } from "react";
import { useRef, useState } from "react";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import {
  allFederations,
  bindings,
  createBinding,
  deleteBinding,
  putBinding,
  roles as fetchRoles,
} from "../api/api";
import type { Assignment, Binding, Federation } from "../api/api";
import {
  assignmentKey,
  assignmentLabel,
  normalizeAssignments,
} from "../api/assignments";
import { errorMessage } from "../api/errors";
import { Drawer, confirmDiscard } from "../parts/drawer";
import { FilterTags } from "../parts/filter-tags";
import type { FilterTag } from "../parts/filter-tags";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { AssignmentList, RoleAssignments } from "../parts/role-assignments";
import { useApiQuery } from "../shell/queries";

type BindingAddKind = "user" | "service" | "federation";

function kindLabel(kind: string): string {
  const text = messages[currentLanguage()];
  return kind === "user"
    ? text.user
    : kind === "service"
      ? text.service
      : kind === "workflow"
        ? text.workflow
        : kind === "trial"
          ? text.trial
          : text.federation;
}

// fed:<federation>:<attribute>:<value>, split on its first three colons; the
// value is the literal remainder and may itself contain colons or slashes.
function decodeFederationPrincipal(principal: string): {
  federationId: string;
  attribute: string;
  value: string;
} {
  const parts = principal.split(":");
  return {
    federationId: parts[1] ?? "",
    attribute: parts[2] ?? "",
    value: parts.slice(3).join(":"),
  };
}

// wf:<workflow> for every job of a workflow, wf:<workflow>:<job> for one job.
function decodeWorkflowPrincipal(principal: string): {
  workflow: string;
  job?: string;
} {
  const [, workflow, job] = principal.split(":");
  return { workflow: workflow ?? "", job };
}

// trial:<run>:<job> for a job of a trial.
function decodeTrialPrincipal(principal: string): { run: string; job: string } {
  const [, run, job] = principal.split(":");
  return { run: run ?? "", job: job ?? "" };
}

// The principal, described for an operator: an account id, a workflow with one
// of its jobs, a job of a trial, or a federation's display name with the one
// attribute that scopes the grant.
function principalLabel(
  binding: Binding,
  federationNames: Record<string, string>,
): string {
  if (binding.kind === "service") return binding.principal.slice("sa:".length);
  if (binding.kind === "workflow") {
    const { workflow, job } = decodeWorkflowPrincipal(binding.principal);
    return job === undefined
      ? messages[currentLanguage()].everyJob(workflow)
      : `${workflow} · ${job}`;
  }
  if (binding.kind === "trial") {
    const { run, job } = decodeTrialPrincipal(binding.principal);
    return messages[currentLanguage()].trialJob(run, job);
  }
  if (binding.kind !== "federation") return binding.principal;
  const { federationId, attribute, value } = decodeFederationPrincipal(
    binding.principal,
  );
  const name = Object.hasOwn(federationNames, federationId)
    ? federationNames[federationId]
    : federationId;
  return `${name} (${attribute}=${value})`;
}

const assignmentFilterFields = (roleNames: string[]) => {
  const text = messages[currentLanguage()];
  return [
    {
      key: "principal",
      label: text.principal,
      default: true,
      placeholder: text.principalPlaceholder,
    },
    {
      key: "role",
      label: text.role,
      options: roleNames.map((name) => ({ value: name, label: name })),
    },
  ];
};

// The one list of role assignments across every principal kind: users,
// service accounts, federation grants, and the workflows and jobs that declare
// roles. Accounts themselves, authentication
// keys, federation configuration and role definitions are separate resources
// reached from their own pages; this page only reads and writes roles,
// uniformly, through /iam/bindings.
export function Assignments(): ReactElement {
  const cache = useQueryClient();
  const can = useAllowed();
  // Choosing roles to assign requires listing them.
  const canWrite = can("replace-principal-bindings", "list-roles");
  const canDelete = can("delete-principal-bindings");
  const text = useMessages(messages);
  const [principal, setPrincipal] = useState("");
  const [role, setRole] = useState("");
  const position = usePageCursor(`assignments:${principal}:${role}`);
  const answer = useApiQuery(
    ["bindings", principal, role, position.cursor, position.limit],
    () =>
      bindings(
        { principal: principal || undefined, role: role || undefined },
        position.cursor,
        position.limit,
      ),
    () => false,
  );
  const canListRoles = can("list-roles") === true;
  const rolesAnswer = useApiQuery(
    ["roles"],
    fetchRoles,
    () => false,
    !canListRoles,
  );
  const roleNames =
    canListRoles && rolesAnswer?.ok
      ? rolesAnswer.value.map((one) => one.name).sort()
      : [];
  const canListFederations = can("list-federations") === true;
  const federationsAnswer = useApiQuery(
    ["federations-all"],
    allFederations,
    () => false,
    !canListFederations,
  );
  const federationList =
    canListFederations && federationsAnswer?.ok ? federationsAnswer.value : [];
  const federationNames: Record<string, string> = {};
  for (const one of federationList)
    federationNames[one.id] = one.name || one.id;
  const bindingList = answer?.ok ? answer.value : [];
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<Binding>();
  const [message, setMessage] = useState("");
  const [failure, setFailure] = useState("");
  const [busy, setBusy] = useState<string>();

  async function refresh(): Promise<void> {
    await cache.invalidateQueries({ queryKey: ["bindings"] });
  }

  async function remove(binding: Binding): Promise<void> {
    if (busy !== undefined || !canDelete) return;
    const label = principalLabel(binding, federationNames);
    if (
      !window.confirm(text.removeConfirm(label))
    )
      return;
    setBusy(binding.principal);
    try {
      const result = await deleteBinding(binding.principal);
      if (!result.ok) {
        setFailure(errorMessage(result.error));
        return;
      }
      setFailure("");
      setMessage(text.removed);
      await refresh();
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <section className="admin-card admin-wide" aria-label={text.iam}>
      <PageActions>
        {canWrite && (
          <Button variant="quiet" onClick={() => setAdding(true)}>
            {text.add}
          </Button>
        )}
      </PageActions>
      <FilterTags
        fields={assignmentFilterFields(roleNames)}
        tags={[
          ...(principal === ""
            ? []
            : [{ field: "principal", value: principal }]),
          ...(role === "" ? [] : [{ field: "role", value: role }]),
        ]}
        onChange={(tags: FilterTag[]) => {
          setPrincipal(
            tags.find((tag) => tag.field === "principal")?.value ?? "",
          );
          setRole(tags.find((tag) => tag.field === "role")?.value ?? "");
        }}
        label={text.filters}
      />
      {answer === undefined && <Note>{text.loading}</Note>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {failure !== "" && <Note error>{failure}</Note>}
      <Table
        caption={text.caption}
        rows={bindingList}
        rowKey={(one) => one.principal}
        columns={[
          {
            key: "principal",
            header: text.principal,
            cell: (one) => canWrite && one.kind !== "trial" ? (
              <button
                className="user-name"
                aria-label={text.editRolesOf(principalLabel(one, federationNames))}
                onClick={() => {
                  setEditing(one);
                  setMessage("");
                }}
              >
                {principalLabel(one, federationNames)}
              </button>
            ) : principalLabel(one, federationNames),
          },
          {
            key: "kind",
            header: text.kind,
            secondary: true,
            cell: (one) => kindLabel(one.kind),
          },
          {
            key: "roles",
            header: text.roles,
            cell: (one) =>
              one.roles.length ? (
                <AssignmentList roles={one.roles} />
              ) : (
                text.noRole
              ),
          },
        ]}
        onRowActivate={(one) => {
          setEditing(one);
          setMessage("");
        }}
        rowActions={canWrite || canDelete ? (one) => (
          <Menu
            label={text.actions(principalLabel(one, federationNames))}
            items={[
              ...(canWrite && one.kind !== "trial" ? [{
                key: "edit",
                label: text.editRoles,
                disabled: busy !== undefined,
                onSelect: () => {
                  setEditing(one);
                  setMessage("");
                },
              }] : []),
              ...(canDelete ? [{
                key: "remove",
                label: text.remove,
                danger: true,
                disabled: busy !== undefined,
                onSelect: () => void remove(one),
              }] : []),
            ]}
          />
        ) : undefined}
        empty={
          answer?.ok ? text.empty : undefined
        }
      />
      <Pagination
        position={position}
        next={
          answer?.ok && answer.value.length === position.limit
            ? answer.value.at(-1)?.principal
            : undefined
        }
        label={text.pages}
      />
      {adding && canWrite && (
        <AddAssignmentDrawer
          federations={federationList}
          onClose={() => setAdding(false)}
          onSaved={async (text) => {
            setFailure("");
            setMessage(text);
            setAdding(false);
            await refresh();
          }}
        />
      )}
      {editing !== undefined && (
        <AssignmentDrawer
          key={editing.principal}
          binding={editing}
          canEdit={canWrite === true && editing.kind !== "trial"}
          label={principalLabel(editing, federationNames)}
          onClose={() => setEditing(undefined)}
          onSaved={async (text) => {
            setFailure("");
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

function AddAssignmentDrawer({
  federations,
  onClose,
  onSaved,
}: {
  federations: Federation[];
  onClose: () => void;
  onSaved: (message: string) => Promise<void>;
}): ReactElement {
  const text = useMessages(messages);
  const frame = useRef<HTMLDialogElement>(null);
  const [kind, setKind] = useState<BindingAddKind>("user");
  const [id, setId] = useState("");
  const [federationId, setFederationId] = useState("");
  const [attribute, setAttribute] = useState("");
  const [value, setValue] = useState("");
  const [roles, setRoles] = useState<Assignment[]>([]);
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const federation = federations.find((one) => one.id === federationId);
  // The value is matched literally against a rendered claim, so it is sent
  // exactly as typed: no trimming.
  const principal =
    kind === "federation"
      ? federationId === "" || attribute === "" || value === ""
        ? ""
        : `fed:${federationId}:${attribute}:${value}`
      : id.trim() === "" || /^(sa|fed|wf):/.test(id.trim())
        ? ""
        : kind === "service"
          ? `sa:${id.trim()}`
          : id.trim();
  const canCreate = principal !== "" && roles.length > 0;
  const dirty =
    id !== "" || federationId !== "" || value !== "" || roles.length > 0;

  async function submit(): Promise<void> {
    if (busy || !canCreate) return;
    setBusy(true);
    setError(undefined);
    try {
      const wanted = normalizeAssignments(roles);
      const answer = await createBinding(principal, wanted);
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        return;
      }
      await onSaved(text.nowHolds(principal, wanted.map(assignmentLabel)));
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
      title={text.add}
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
            <label className="fld__k" htmlFor="binding-kind">
              {text.kind}
            </label>
            <select
              id="binding-kind"
              value={kind}
              onChange={(event) =>
                setKind(event.target.value as BindingAddKind)
              }
            >
              <option value="user">{text.user}</option>
              <option value="service">{text.service}</option>
              {federations.length > 0 && (
                <option value="federation">{text.federation}</option>
              )}
            </select>
          </div>
          {kind === "federation" ? (
            <>
              <div className="fld">
                <label className="fld__k" htmlFor="binding-federation">
                  {text.federation}
                </label>
                <select
                  id="binding-federation"
                  value={federationId}
                  onChange={(event) => {
                    setFederationId(event.target.value);
                    setAttribute("");
                    setValue("");
                  }}
                >
                  <option value="">{text.chooseFederation}</option>
                  {federations.map((one) => (
                    <option key={one.id} value={one.id}>
                      {one.name || one.id}
                    </option>
                  ))}
                </select>
              </div>
              {federation !== undefined && (
                <>
                  <div className="fld">
                    <label className="fld__k" htmlFor="binding-attribute">
                      {text.attribute}
                    </label>
                    <select
                      id="binding-attribute"
                      value={attribute}
                      onChange={(event) => setAttribute(event.target.value)}
                    >
                      <option value="">{text.chooseAttribute}</option>
                      <option value="subject">subject</option>
                      {federation.attributes.map((one) => (
                        <option key={one.name} value={one.name}>
                          {one.name}
                        </option>
                      ))}
                    </select>
                  </div>
                  <div className="fld">
                    <label className="fld__k" htmlFor="binding-value">
                      {text.value}
                    </label>
                    <input
                      id="binding-value"
                      value={value}
                      spellCheck={false}
                      aria-describedby="binding-value-n"
                      onChange={(event) => setValue(event.target.value)}
                    />
                    <span className="fld__n" id="binding-value-n">
                      {text.valueHint}
                    </span>
                  </div>
                  {federation.attributes.length === 0 && (
                    <p className="iam-group__n">{text.noAttribute}</p>
                  )}
                </>
              )}
            </>
          ) : (
            <div className="fld">
              <label className="fld__k" htmlFor="binding-id">
                {kind === "user" ? text.userId : text.serviceId}
              </label>
              <input
                id="binding-id"
                value={id}
                autoFocus
                spellCheck={false}
                aria-describedby="binding-id-n"
                onChange={(event) => setId(event.target.value)}
              />
              <span className="fld__n" id="binding-id-n">
                {text.mustExist}
              </span>
            </div>
          )}
          <RoleAssignments of={text.thisAssignment} roles={roles} set={setRoles} />
          {error !== undefined && (
            <p className="iam-warn" role="alert">
              {error}
            </p>
          )}
          <div className="admin-actions">
            <Button variant="primary" type="submit" disabled={!canCreate}>
              {busy ? text.adding : text.add}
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

// Shows a role assignment; principals who may update bindings edit its roles.
function AssignmentDrawer({
  binding,
  canEdit,
  label,
  onClose,
  onSaved,
}: {
  binding: Binding;
  canEdit: boolean;
  label: string;
  onClose: () => void;
  onSaved: (message: string) => Promise<void>;
}): ReactElement {
  const text = useMessages(messages);
  const frame = useRef<HTMLDialogElement>(null);
  const canOpenTrial = useAllowed(true)("read-run");
  const canOpenWorkflow = useAllowed()("list-definitions-workflows");
  const [roles, setRoles] = useState<Assignment[]>(binding.roles);
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const wanted = normalizeAssignments(roles);
  const dirty =
    JSON.stringify(wanted.map(assignmentKey).sort()) !==
    JSON.stringify(binding.roles.map(assignmentKey).sort());

  async function submit(): Promise<void> {
    if (busy || !dirty) return;
    setBusy(true);
    setError(undefined);
    try {
      const answer = await putBinding(binding.principal, wanted, binding.etag);
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        return;
      }
      const sessionNote =
        binding.kind === "user" || binding.kind === "service"
          ? text.sessionsRevoked
          : "";
      await onSaved(`${text.rolesSaved(label)}${sessionNote}`);
      frame.current?.close();
    } finally {
      setBusy(false);
    }
  }

  const identity = [
    {
      label: text.principal,
      value:
        binding.kind === "workflow" && canOpenWorkflow ? (
          <Link
            to="/workflows"
            search={{
              workflow: decodeWorkflowPrincipal(binding.principal).workflow,
            }}
          >
            {label}
          </Link>
        ) : binding.kind === "trial" && canOpenTrial ? (
          <Link
            to="/runs/$run"
            params={{ run: decodeTrialPrincipal(binding.principal).run }}
          >
            {label}
          </Link>
        ) : (
          label
        ),
    },
    { label: text.type, value: kindLabel(binding.kind) },
  ];
  const declared = (binding.kind === "workflow" ||
    binding.kind === "trial") && (
    <p className="iam-group__n">
      {binding.kind === "trial" ? text.ofTrial : text.declared}
    </p>
  );

  if (!canEdit) {
    return (
      <Drawer frame={frame} busy={false} onClose={onClose} title={text.access}>
        <div className="drawer__b">
          <Properties
            columns={1}
            items={[
              ...identity,
              {
                label: text.roles,
                value: binding.roles.length ? <AssignmentList roles={binding.roles} /> : text.noRole,
              },
            ]}
          />
          {declared}
          <div className="admin-actions">
            <Button
              variant="outline"
              type="button"
              onClick={() => frame.current?.close()}
            >
              {text.close}
            </Button>
          </div>
        </div>
      </Drawer>
    );
  }

  return (
    <Drawer
      frame={frame}
      busy={busy}
      dirty={dirty}
      onClose={onClose}
      title={text.editAccess}
    >
      <form
        className="drawer__b"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <fieldset disabled={busy}>
          <Properties columns={1} items={identity} />
          {declared}
          <RoleAssignments of={label} roles={roles} set={setRoles} />
          {error !== undefined && (
            <p className="iam-warn" role="alert">
              {error}
            </p>
          )}
          <div className="admin-actions">
            <Button variant="primary" type="submit" disabled={!dirty}>
              {busy ? text.saving : text.save}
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

// Reached directly from the IAM route; access-settings.tsx's IAM combinator
// wraps the same `Assignments` in the same layout for its own "assignments"
// section, so router navigation and that combinator produce the same page.
export function IAMAssignments(): ReactElement {
  return (
    <div className="admin-layout admin-layout--one">
      <Assignments />
    </div>
  );
}

const messages = defineMessages({
  en: {
    iam: "IAM",
    user: "User",
    service: "Service account",
    federation: "Federation",
    workflow: "Workflow",
    everyJob: (workflow: string) => `${workflow} · every job`,
    declared:
      "Changes here take effect immediately. The next publication restores the roles declared in the workflow.",
    trial: "Trial",
    trialJob: (run: string, job: string) => `Trial ${run} · ${job}`,
    ofTrial:
      "The draft it runs declares these roles. They are removed when the trial ends.",
    principal: "Principal",
    principalPlaceholder: "principal:value",
    role: "Role",
    roles: "Roles",
    kind: "Kind",
    type: "Type",
    removeConfirm: (label: string) =>
      `Remove this role assignment? ${label} loses these roles.`,
    removed: "Role assignment removed.",
    add: "Add role assignment",
    filters: "Role assignment filters",
    loading: "Reading the role assignments.",
    caption: "Role assignments",
    editRolesOf: (label: string) => `Edit roles of ${label}`,
    noRole: "No role",
    actions: (label: string) => `Actions for ${label}`,
    editRoles: "Edit roles",
    remove: "Remove role assignment",
    empty: "No role assignment matches these filters.",
    pages: "Role assignment pages",
    nowHolds: (principal: string, roles: string[]) =>
      `${principal} now holds ${roles.join(", ") || "no role"}.`,
    chooseFederation: "Choose a federation",
    attribute: "Attribute",
    chooseAttribute: "Choose an attribute",
    value: "Value",
    valueHint:
      "What the attribute's template must render to, such as org/name:refs/heads/main. Exactly one attribute scopes a federated assignment.",
    noAttribute:
      "This federation maps no attribute yet: only its identity can be required. Add attributes on the federations page.",
    userId: "User identifier",
    serviceId: "Service account identifier",
    mustExist: "Enter an existing account ID without a sa:, fed:, wf: or trial: prefix.",
    thisAssignment: "this role assignment",
    adding: "Adding…",
    cancel: "Cancel",
    sessionsRevoked: " Its sessions were revoked.",
    rolesSaved: (label: string) => `Roles of ${label} saved.`,
    editAccess: "Edit access",
    access: "Role assignment",
    close: "Close",
    saving: "Saving…",
    save: "Save roles",
  },
  fr: {
    iam: "IAM",
    user: "Utilisateur",
    service: "Compte de service",
    federation: "Fédération",
    workflow: "Workflow",
    everyJob: (workflow) => `${workflow} · chaque job`,
    declared:
      "Les modifications prennent effet immédiatement. La prochaine publication rétablit les rôles déclarés dans le workflow.",
    trial: "Essai",
    trialJob: (run, job) => `Essai ${run} · ${job}`,
    ofTrial:
      "Le brouillon qu'il exécute déclare ces rôles. Ils sont retirés quand l'essai se termine.",
    principal: "Principal",
    principalPlaceholder: "principal:valeur",
    role: "Rôle",
    roles: "Rôles",
    kind: "Type",
    type: "Type",
    removeConfirm: (label) =>
      `Retirer cette attribution de rôle ? ${label} perd ces rôles.`,
    removed: "Attribution de rôle retirée.",
    add: "Ajouter une attribution de rôle",
    filters: "Filtres des attributions de rôles",
    loading: "Lecture des attributions de rôles.",
    caption: "Attributions de rôles",
    editRolesOf: (label) => `Modifier les rôles de ${label}`,
    noRole: "Aucun rôle",
    actions: (label) => `Actions pour ${label}`,
    editRoles: "Modifier les rôles",
    remove: "Retirer l'attribution de rôle",
    empty: "Aucune attribution de rôle ne correspond à ces filtres.",
    pages: "Pages d'attributions de rôles",
    nowHolds: (principal, roles) =>
      `${principal} détient désormais ${roles.join(", ") || "aucun rôle"}.`,
    chooseFederation: "Choisir une fédération",
    attribute: "Attribut",
    chooseAttribute: "Choisir un attribut",
    value: "Valeur",
    valueHint:
      "Ce que le modèle de l'attribut doit produire, par exemple org/name:refs/heads/main. Un seul attribut détermine la portée d'une attribution fédérée.",
    noAttribute:
      "Cette fédération ne définit encore aucun attribut : seule son identité peut être exigée. Ajoutez des attributs sur la page des fédérations.",
    userId: "Identifiant de l'utilisateur",
    serviceId: "Identifiant du compte de service",
    mustExist:
      "Saisissez l'identifiant d'un compte existant, sans préfixe sa:, fed:, wf: ou trial:.",
    thisAssignment: "cette attribution de rôle",
    adding: "Ajout…",
    cancel: "Annuler",
    sessionsRevoked: " Ses sessions ont été révoquées.",
    rolesSaved: (label) => `Rôles de ${label} enregistrés.`,
    editAccess: "Modifier l'accès",
    access: "Attribution de rôle",
    close: "Fermer",
    saving: "Enregistrement…",
    save: "Enregistrer les rôles",
  },
});
