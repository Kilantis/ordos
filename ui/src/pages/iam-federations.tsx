import { useAllowed } from "../shell/permissions";
import { Properties } from "../../../design-system/src/components/Properties";
import { Checkbox } from "../../../design-system/src/components/Checkbox";
import { Table } from "../../../design-system/src/components/Table";
import { Menu } from "../../../design-system/src/components/Menu";
import { PageActions } from "../shell/actions";
import { Button } from "../../../design-system/src/components/Button";
import { Link } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import type { ReactElement } from "react";
import { useRef, useState } from "react";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import {
  createFederation,
  deleteFederation,
  federations,
  putFederation,
} from "../api/api";
import type { Attribute, Federation, FederationBody } from "../api/api";
import { errorMessage } from "../api/errors";
import { Drawer, confirmDiscard } from "../parts/drawer";
import { FilterTags } from "../parts/filter-tags";
import type { FilterTag } from "../parts/filter-tags";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { useApiQuery } from "../shell/queries";

export function IAMFederations(): ReactElement {
  const cache = useQueryClient();
  const can = useAllowed();
  const text = useMessages(messages);
  const federationFilterFields = [
    { key: "name", label: text.name, default: true, placeholder: text.search },
  ];
  const [name, setName] = useState("");
  const position = usePageCursor(`federations:${name}`);
  const answer = useApiQuery(
    ["federations", position.cursor, position.limit, name],
    () => federations(position.cursor, position.limit, name || undefined),
    () => false,
  );
  const federationList = answer?.ok ? answer.value : [];
  const [opened, setOpen] = useState<Federation>();
  const [creating, setCreating] = useState(false);
  const [message, setMessage] = useState("");

  async function refresh(): Promise<void> {
    await cache.invalidateQueries({ queryKey: ["federations"] });
  }

  return (
    <div className="admin-layout admin-layout--one">
      <section
        className="admin-card admin-wide"
        aria-label={text.federations}
      >
        <PageActions>
          {can("create-federation") && (
            <Button variant="quiet" onClick={() => setCreating(true)}>
              {text.add}
            </Button>
          )}
        </PageActions>
        <FilterTags
          fields={federationFilterFields}
          tags={name === "" ? [] : [{ field: "name", value: name }]}
          onChange={(tags: FilterTag[]) =>
            setName(tags.find((tag) => tag.field === "name")?.value ?? "")
          }
          label={text.filters}
        />
        {answer === undefined && <Note>{text.loading}</Note>}
        {answer !== undefined && !answer.ok && (
          <Note error>{errorMessage(answer.error)}</Note>
        )}
        {creating && can("create-federation") && (
          <FederationDrawer
            onClose={() => setCreating(false)}
            onSaved={async (text, saved) => {
              setMessage(text);
              setCreating(false);
              setOpen(saved);
              await refresh();
            }}
            onRefused={() => void refresh()}
          />
        )}
        <Table
          caption={text.caption}
          rows={federationList}
          rowKey={(one) => one.id}
          columns={[
            {
              key: "name",
              header: text.name,
              cell: (one) => (
                <button
                  className="user-name"
                  aria-label={text.open(one.id)}
                  onClick={() => setOpen(one)}
                >
                  {one.name || one.id}
                </button>
              ),
            },
            {
              key: "issuer",
              header: text.issuer,
              secondary: true,
              cell: (one) => one.issuer,
            },
            {
              key: "state",
              header: text.state,
              cell: (one) => (one.enabled ? text.enabled : text.disabled),
            },
          ]}
          onRowActivate={(one) => setOpen(one)}
          rowActions={(one) => (
            <Menu
              label={text.actions(one.name || one.id)}
              items={[
                { key: "open", label: text.view, onSelect: () => setOpen(one) },
              ]}
            />
          )}
          empty={
            answer?.ok
              ? name === ""
                ? text.empty
                : text.noMatch
              : undefined
          }
        />
        <Pagination
          position={position}
          next={
            answer?.ok && answer.value.length === position.limit
              ? answer.value.at(-1)?.id
              : undefined
          }
          label={text.pages}
        />
        {opened !== undefined && (
          <FederationDrawer
            key={opened.id + opened.etag}
            existing={opened}
            onClose={() => setOpen(undefined)}
            onSaved={async (text, saved) => {
              setOpen(saved);
              setMessage(text);
              await refresh();
            }}
            onRefused={() => void refresh()}
            onDeleted={async (text) => {
              setMessage(text);
              setOpen(undefined);
              await refresh();
            }}
          />
        )}
        <p className="admin-feedback" role="status">
          {message}
        </p>
      </section>
    </div>
  );
}

function FederationDrawer({
  existing,
  onClose,
  onSaved,
  onRefused,
  onDeleted,
}: {
  existing?: Federation;
  onClose: () => void;
  onSaved: (message: string, saved: Federation) => Promise<void>;
  onRefused: () => void;
  onDeleted?: (message: string) => Promise<void>;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed();
  const canWrite = can(existing ? "update-federation" : "create-federation");
  const frame = useRef<HTMLDialogElement>(null);
  const [editing, setEditing] = useState(existing === undefined);
  const [id, setId] = useState(existing?.id ?? "");
  const [name, setName] = useState(existing?.name ?? "");
  const [issuer, setIssuer] = useState(existing?.issuer ?? "");
  const [discoveryURL, setDiscoveryURL] = useState(
    existing?.discoveryURL ?? "",
  );
  const [audiences, setAudiences] = useState(
    existing?.audiences.join(", ") ?? "",
  );
  const [caBundle, setCaBundle] = useState(existing?.caBundle ?? "");
  const [enabled, setEnabled] = useState(existing?.enabled ?? true);
  const [subject, setSubject] = useState(existing?.subject.value ?? "{{sub}}");
  const [attributes, setAttributes] = useState<Attribute[]>(
    existing?.attributes ?? [],
  );
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  const initial = JSON.stringify({
    id: existing?.id ?? "",
    name: existing?.name ?? "",
    issuer: existing?.issuer ?? "",
    discoveryURL: existing?.discoveryURL ?? "",
    audiences: existing?.audiences.join(", ") ?? "",
    caBundle: existing?.caBundle ?? "",
    enabled: existing?.enabled ?? true,
    subject: existing?.subject.value ?? "{{sub}}",
    attributes: existing?.attributes ?? [],
  });
  const dirty =
    JSON.stringify({
      id,
      name,
      issuer,
      discoveryURL,
      audiences,
      caBundle,
      enabled,
      subject,
      attributes,
    }) !== initial;

  function updateAttribute(at: number, patch: Partial<Attribute>): void {
    setAttributes(
      attributes.map((one, i) => (i === at ? { ...one, ...patch } : one)),
    );
  }

  async function submit(): Promise<void> {
    if (busy || !canWrite) return;
    if (attributes.some((attribute) => !attribute.name.trim() || !attribute.value.trim())) {
      setError(text.incompleteAttribute);
      return;
    }
    if (!issuer.startsWith("https://")) {
      setError(text.issuerHttps);
      return;
    }
    if (discoveryURL !== "" && !discoveryURL.startsWith("https://")) {
      setError(text.discoveryHttps);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      const body: FederationBody = {
        id,
        issuer,
        name: name === "" ? undefined : name,
        discoveryURL: discoveryURL === "" ? undefined : discoveryURL,
        audiences: audiences
          .split(",")
          .map((one) => one.trim())
          .filter((one) => one !== ""),
        caBundle: caBundle === "" ? undefined : caBundle,
        // Names are slugs and may be trimmed; a template renders a value
        // matched literally, so it is sent exactly as typed.
        attributes: attributes
          .map((one) => ({ name: one.name.trim(), value: one.value })),
        subject: { value: subject },
        enabled,
      };
      const answer =
        existing === undefined
          ? await createFederation(body)
          : await putFederation(existing.id, body, existing.etag);
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        onRefused();
        return;
      }
      await onSaved(
        existing === undefined
          ? text.created(answer.value.id)
          : text.saved(answer.value.id),
        answer.value,
      );
      if (existing === undefined) frame.current?.close();
      else setEditing(false);
    } finally {
      setBusy(false);
    }
  }

  async function remove(): Promise<void> {
    if (busy || !can("delete-federation") || existing === undefined || onDeleted === undefined) return;
    if (
      !window.confirm(text.deleteConfirm(existing.id))
    )
      return;
    setBusy(true);
    try {
      const answer = await deleteFederation(existing.id);
      if (!answer.ok) {
        setError(errorMessage(answer.error));
        onRefused();
        return;
      }
      await onDeleted(text.deleted(existing.id));
    } finally {
      setBusy(false);
    }
  }

  const field = (suffix: string): string =>
    `${existing?.id ?? "new"}-${suffix}`;

  return (
    <Drawer
      frame={frame}
      busy={busy}
      dirty={dirty}
      onClose={onClose}
      title={
        existing === undefined
          ? text.add
          : text.title(existing.name || existing.id)
      }
    >
      {!editing && existing ? (
        <div className="drawer__b ds-detail">
          <Properties
            columns={1}
            items={[
              { label: text.identifier, value: existing.id },
              {
                label: text.status,
                value: existing.enabled ? text.enabled : text.disabled,
              },
              { label: text.issuer, value: existing.issuer },
              {
                label: text.discovery,
                value: existing.discoveryURL || text.issuerDiscovery,
              },
              {
                label: text.audiences,
                value: existing.audiences.join(", ") || text.none,
              },
              {
                label: text.identityTemplate,
                value: <code>{existing.subject.value}</code>,
              },
            ]}
          />
          <h3>{text.attributes}</h3>
          {existing.attributes.length ? (
            <Properties
              columns={1}
              items={existing.attributes.map((one) => ({
                label: one.name,
                value: <code>{one.value}</code>,
              }))}
            />
          ) : (
            <p>{text.noAttributes}</p>
          )}
          {existing.caBundle && (
            <details>
              <summary>{text.caBundle}</summary>
              <pre className="ds-code">{existing.caBundle}</pre>
            </details>
          )}
          <div className="admin-actions">
            {canWrite && (
              <Button variant="primary" onClick={() => setEditing(true)}>
                {text.edit}
              </Button>
            )}
            {onDeleted && can("delete-federation") && (
              <Button
                variant="danger"
                disabled={busy}
                onClick={() => void remove()}
              >
                {text.delete}
              </Button>
            )}
          </div>
          {error && <p role="alert">{error}</p>}
        </div>
      ) : (
        <form
          className="drawer__b"
          onSubmit={(event) => {
            event.preventDefault();
            void submit();
          }}
        >
          <fieldset disabled={busy || !canWrite}>
            <div className="admin-fields">
              <div className="fld">
                {existing === undefined ? (
                  <>
                    <label className="fld__k" htmlFor="federation-id">
                      {text.identifier}
                    </label>
                    <input
                      id="federation-id"
                      value={id}
                      required
                      autoFocus
                      spellCheck={false}
                      aria-describedby="federation-id-n"
                      onChange={(event) => setId(event.target.value)}
                    />
                    <span className="fld__n" id="federation-id-n">
                      {text.idHint}
                    </span>
                  </>
                ) : (
                  <>
                    <span className="fld__k">{text.identifier}</span>
                    <p className="drawer__fixed">{existing.id}</p>
                  </>
                )}
              </div>
              <div className="fld">
                <label className="fld__k" htmlFor={field("name")}>
                  {text.displayName}
                </label>
                <input
                  id={field("name")}
                  value={name}
                  onChange={(event) => setName(event.target.value)}
                />
              </div>
              <div className="fld">
                <label className="fld__k" htmlFor={field("issuer")}>
                  {text.issuer}
                </label>
                <input
                  id={field("issuer")}
                  value={issuer}
                  required
                  spellCheck={false}
                  placeholder="https://token.actions.githubusercontent.com"
                  aria-describedby={field("issuer-n")}
                  onChange={(event) => setIssuer(event.target.value)}
                />
                <span className="fld__n" id={field("issuer-n")}>
                  {text.issuerHint}
                </span>
              </div>
              <div className="fld">
                <label className="fld__k" htmlFor={field("discovery")}>
                  {text.discovery}
                </label>
                <input
                  id={field("discovery")}
                  value={discoveryURL}
                  spellCheck={false}
                  aria-describedby={field("discovery-n")}
                  onChange={(event) => setDiscoveryURL(event.target.value)}
                />
                <span className="fld__n" id={field("discovery-n")}>
                  {text.discoveryHint}
                </span>
              </div>
              <div className="fld">
                <label className="fld__k" htmlFor={field("audiences")}>
                  {text.audiences}
                </label>
                <input
                  id={field("audiences")}
                  value={audiences}
                  spellCheck={false}
                  aria-describedby={field("audiences-n")}
                  onChange={(event) => setAudiences(event.target.value)}
                />
                <span className="fld__n" id={field("audiences-n")}>
                  {text.audiencesHint}
                </span>
              </div>
              <div className="fld">
                <label className="fld__k" htmlFor={field("ca")}>
                  {text.extraCaBundle}
                </label>
                <textarea
                  id={field("ca")}
                  className="drawer__long"
                  rows={4}
                  value={caBundle}
                  spellCheck={false}
                  aria-describedby={field("ca-n")}
                  onChange={(event) => setCaBundle(event.target.value)}
                />
                <span className="fld__n" id={field("ca-n")}>
                  {text.caHint}
                </span>
              </div>
              <Checkbox
                className="tick"
                checked={enabled}
                onChange={(event) => setEnabled(event.target.checked)}
                label={
                  <>
                    <span>{text.enabled}</span>
                  </>
                }
              />

              <div className="fld">
                <label className="fld__k" htmlFor={field("subject")}>
                  {text.identityTemplate}
                </label>
                <input
                  id={field("subject")}
                  value={subject}
                  spellCheck={false}
                  placeholder="{{sub}}"
                  aria-describedby={field("subject-n")}
                  onChange={(event) => setSubject(event.target.value)}
                />
                <span className="fld__n" id={field("subject-n")}>
                  {text.subjectHint}
                </span>
              </div>

              <fieldset className="iam-group">
                <legend className="iam-group__k">{text.attributes}</legend>
                <div className="iam-group">
                  {attributes.map((one, at) => (
                    <div className="iam-group" key={at}>
                      <fieldset>
                        <div className="fld">
                          <label className="fld__k" htmlFor={`attr-name-${at}`}>
                            {text.name}
                          </label>
                          <input
                            id={`attr-name-${at}`}
                            value={one.name}
                            spellCheck={false}
                            placeholder="target"
                            onChange={(event) =>
                              updateAttribute(at, { name: event.target.value })
                            }
                          />
                        </div>
                        <div className="fld">
                          <label
                            className="fld__k"
                            htmlFor={`attr-value-${at}`}
                          >
                            {text.valueTemplate}
                          </label>
                          <input
                            id={`attr-value-${at}`}
                            value={one.value}
                            spellCheck={false}
                            placeholder="{{repository}}:{{ref}}"
                            onChange={(event) =>
                              updateAttribute(at, { value: event.target.value })
                            }
                          />
                        </div>
                        <Button
                          variant="outline"
                          type="button"
                          aria-label={text.removeAttribute(one.name || at)}
                          onClick={() =>
                            setAttributes(attributes.filter((_, i) => i !== at))
                          }
                        >
                          {text.remove}
                        </Button>
                      </fieldset>
                    </div>
                  ))}
                </div>
                <Button
                  variant="outline"
                  type="button"
                  onClick={() =>
                    setAttributes([...attributes, { name: "", value: "" }])
                  }
                >
                  {text.addAttribute}
                </Button>
                <span className="iam-group__n">{text.attributesHint}</span>
              </fieldset>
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
                  : existing === undefined
                    ? text.create
                    : text.save}
              </Button>
              {existing !== undefined && onDeleted !== undefined && can("delete-federation") && (
                <Button
                  variant="danger"
                  type="button"
                  disabled={busy}
                  onClick={() => void remove()}
                >
                  {text.delete}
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
      {existing !== undefined && can("list-iam-bindings") && (
        <p className="drawer__b">
          <Link to="/iam/assignments">{text.manageAssignments}</Link>
        </p>
      )}
    </Drawer>
  );
}

const messages = defineMessages({
  en: {
    federations: "Identity federations",
    name: "Name",
    search: "Search federations…",
    add: "Add federation",
    filters: "Federation filters",
    loading: "Loading federations…",
    caption: "Configured federations",
    open: (id: string) => `Open ${id}`,
    issuer: "Issuer",
    state: "State",
    enabled: "Enabled",
    disabled: "Disabled",
    actions: (name: string) => `Actions for ${name}`,
    view: "View",
    empty: "No federation configured.",
    noMatch: "No federation matches this name.",
    pages: "Federation pages",
    incompleteAttribute: "Enter a name and a value template for each attribute.",
    issuerHttps: "The issuer must be an HTTPS URL.",
    discoveryHttps: "Enter an HTTPS discovery URL or leave the field blank.",
    created: (id: string) => `Federation ${id} created.`,
    saved: (id: string) => `Federation ${id} saved.`,
    deleteConfirm: (id: string) =>
      `Delete ${id}? Its grants are removed with it, and tokens from this issuer stop authenticating.`,
    deleted: (id: string) => `Federation ${id} deleted.`,
    title: (name: string) => `Federation ${name}`,
    identifier: "Identifier",
    status: "Status",
    discovery: "Discovery URL",
    issuerDiscovery: "Issuer discovery",
    audiences: "Audiences",
    none: "None",
    identityTemplate: "Identity template",
    attributes: "Attributes",
    noAttributes: "No attributes.",
    caBundle: "Trusted CA bundle",
    edit: "Edit federation",
    delete: "Delete federation",
    idHint:
      "Lowercase letters, digits and hyphens. Used in binding principals (fed:<id>:<attribute>:<value>) and cannot be changed later.",
    displayName: "Display name",
    issuerHint: "Enter the HTTPS URL that exactly matches the token's iss claim.",
    discoveryHint: "Leave blank to use /.well-known/openid-configuration under the issuer URL.",
    audiencesHint: "Separate audiences with commas. The token's aud claim must include at least one of them.",
    extraCaBundle: "Extra trusted CA bundle",
    caHint:
      "Optional PEM certificate(s) for a privately hosted issuer. System roots are always trusted; TLS verification is never disabled.",
    subjectHint:
      "Use claims such as {{sub}} or {{repository}}:{{ref}} to identify callers. ordos rejects tokens if a referenced claim is missing or is not a scalar.",
    valueTemplate: "Value template",
    removeAttribute: (name: string | number) => `Remove attribute ${name}`,
    remove: "Remove",
    addAttribute: "Add attribute",
    attributesHint:
      'A role assignment requires exactly one of these attributes to render to an exact value. "subject" is reserved for the identity above.',
    saving: "Saving…",
    create: "Create federation",
    save: "Save federation",
    cancel: "Cancel",
    manageAssignments: "Manage this federation's role assignments in IAM",
  },
  fr: {
    federations: "Fédérations d'identité",
    name: "Nom",
    search: "Rechercher des fédérations…",
    add: "Ajouter une fédération",
    filters: "Filtres des fédérations",
    loading: "Lecture des fédérations.",
    caption: "Fédérations configurées",
    open: (id) => `Ouvrir ${id}`,
    issuer: "Émetteur",
    state: "État",
    enabled: "Activée",
    disabled: "Désactivée",
    actions: (name) => `Actions pour ${name}`,
    view: "Afficher",
    empty: "Aucune fédération configurée.",
    noMatch: "Aucune fédération ne correspond à ce nom.",
    pages: "Pages de fédérations",
    incompleteAttribute: "Saisissez un nom et un modèle de valeur pour chaque attribut.",
    issuerHttps: "L'émetteur doit être une URL https://.",
    discoveryHttps:
      "L'URL de découverte doit être une URL https://, ou rester vide.",
    created: (id) => `Fédération ${id} créée.`,
    saved: (id) => `Fédération ${id} enregistrée.`,
    deleteConfirm: (id) =>
      `Supprimer ${id} ? Ses attributions de rôles sont supprimées avec elle, et les tokens de cet émetteur ne permettent plus de s'authentifier.`,
    deleted: (id) => `Fédération ${id} supprimée.`,
    title: (name) => `Fédération ${name}`,
    identifier: "Identifiant",
    status: "État",
    discovery: "URL de découverte",
    issuerDiscovery: "Découverte via l'émetteur",
    audiences: "Audiences",
    none: "Aucune",
    identityTemplate: "Modèle d'identité",
    attributes: "Attributs",
    noAttributes: "Aucun attribut.",
    caBundle: "Bundle CA de confiance",
    edit: "Modifier la fédération",
    delete: "Supprimer la fédération",
    idHint:
      "Lettres minuscules, chiffres et tirets. Utilisé dans les principals des attributions (fed:<id>:<attribute>:<value>) et non modifiable par la suite.",
    displayName: "Nom affiché",
    issuerHint:
      "Doit commencer par https://. Correspond exactement au claim iss du token.",
    discoveryHint: "Vide : émetteur + /.well-known/openid-configuration.",
    audiencesHint:
      "Séparées par des virgules. L'aud d'un token doit recouper cette liste.",
    extraCaBundle: "Bundle CA de confiance supplémentaire",
    caHint:
      "Certificat(s) PEM facultatif(s) pour un émetteur hébergé en privé. Les racines du système sont toujours de confiance ; la vérification TLS n'est jamais désactivée.",
    subjectHint:
      "Ce qui distingue deux appelants de cette fédération, par exemple {{sub}} ou {{repository}}:{{ref}}. Un claim absent ou non scalaire entraîne le refus du token.",
    valueTemplate: "Modèle de valeur",
    removeAttribute: (name) => `Retirer l'attribut ${name}`,
    remove: "Retirer",
    addAttribute: "Ajouter un attribut",
    attributesHint:
      "Une attribution de rôle exige qu'exactement un de ces attributs produise une valeur exacte. \"subject\" est réservé à l'identité ci-dessus.",
    saving: "Enregistrement…",
    create: "Créer la fédération",
    save: "Enregistrer la fédération",
    cancel: "Annuler",
    manageAssignments:
      "Gérer les attributions de rôles de cette fédération dans IAM",
  },
});
