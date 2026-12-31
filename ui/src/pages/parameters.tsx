import { Properties } from "../../../design-system/src/components/Properties";
import { Plus } from "../../../design-system/src/components/icons";
import "./credential-lists.css";
import { Table } from "../../../design-system/src/components/Table";
import { Menu } from "../../../design-system/src/components/Menu";
import { FilterTags, type FilterTag } from "../parts/filter-tags";
import { Button } from "../../../design-system/src/components/Button";
import { PageActions } from "../shell/actions";
import { ModeSwitch } from "../parts/mode-switch";
import { ConfigurationSource } from "./configuration-source";
import { useConfigurationEditor } from "./configuration-editor";
import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import {
  parameters,
  parameter,
  putParameter,
  deleteParameter,
} from "../api/parameters";
import type { Parameter } from "../api/parameters";
import { formatDateTime } from "../format";
import { errorMessage } from "../api/errors";
import { Drawer } from "../parts/drawer";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { useApiQuery } from "../shell/queries";
import { useAllowed } from "../shell/permissions";

export function Parameters() {
  const cache = useQueryClient();
  const text = useMessages(messages);
  const can = useAllowed();
  const canWrite = can("put-parameter");
  const canDelete = can("delete-parameter");
  const [tags, setTags] = useState<FilterTag[]>([]);
  const name = tags.find((tag) => tag.field === "name")?.value;
  const prefix = tags.find((tag) => tag.field === "prefix")?.value;
  const [order, setOrder] = useState<"asc" | "desc">("asc");
  const position = usePageCursor(
    JSON.stringify(["parameters", name, prefix, order]),
  );
  const answer = useApiQuery(
    ["parameters", position.cursor, position.limit, name, prefix, order],
    () =>
      parameters(position.cursor, position.limit, name, order, prefix),
    () => false,
  );
  const [opened, setOpened] = useState<string>();
  const [editing, setEditing] = useState(false);
  const [message, setMessage] = useState("");
  const [failure, setFailure] = useState("");
  const [removing, setRemoving] = useState<string>();
  const { yaml, showYaml, editStateChanged, guard } = useConfigurationEditor();
  const detail = useApiQuery(
    ["parameter", opened],
    () => parameter(opened!),
    () => false,
    opened === undefined || opened === "",
  );
  function open(name: string, edit = false) {
    setEditing(edit || name === "");
    setMessage("");
    setFailure("");
    setOpened(name);
  }
  async function refresh() {
    await cache.invalidateQueries({ queryKey: ["parameters"] });
    await cache.invalidateQueries({ queryKey: ["parameter"] });
  }
  async function remove(name: string, etag: string) {
    if (removing || !window.confirm(text.deleteConfirm(name))) return;
    setMessage("");
    setRemoving(name);
    setFailure("");
    try {
      const result = await deleteParameter(name, etag);
      if (!result.ok) {
        setFailure(errorMessage(result.error));
        await refresh();
        return;
      }
      setMessage(text.deleted(name));
      await refresh();
    } finally {
      setRemoving(undefined);
    }
  }
  if (yaml)
    return (
      <div className="admin-layout admin-layout--one">
        {guard}
        <PageActions>
          <ModeSwitch yaml show={showYaml} />
        </PageActions>
        <ConfigurationSource
          onEditStateChange={editStateChanged}
          subject="parameters"
          editable={canWrite === true}
          applied={() => void refresh()}
        />
      </div>
    );
  return (
    <div className="admin-layout admin-layout--one">
      {guard}
      <section
        className="admin-card admin-wide credential-list"
        aria-label={text.parameters}
      >
        <div className="admin-card__heading">
          <div>
            <p>{text.notMasked}</p>
          </div>
          <PageActions>
            {canWrite && (
              <Button variant="quiet" type="button" onClick={() => open("")}>
                <Plus size={16} /> {text.add}
              </Button>
            )}
            <ModeSwitch yaml={false} show={showYaml} />
          </PageActions>
        </div>
        <FilterTags
          fields={[
            { key: "name", label: text.name, default: true },
            { key: "prefix", label: text.prefix },
          ]}
          tags={tags}
          onChange={setTags}
        />
        {answer === undefined && <Note>{text.loading}</Note>}
        {answer && !answer.ok && (
          <Note error>{errorMessage(answer.error)}</Note>
        )}
        {failure && <Note error>{failure}</Note>}
        <Table
          caption={text.caption}
          rows={answer?.ok ? answer.value : []}
          rowKey={(item) => item.name}
          onRowActivate={(item) => open(item.name)}
          sort={{ field: "name", direction: order }}
          onSortChange={(sort) => setOrder(sort.direction)}
          columns={[
            {
              key: "name",
              sortable: true,
              header: text.name,
              cell: (item) => (
                <button
                  className="credential-name"
                  aria-label={text.open(item.name)}
                  onClick={() => open(item.name)}
                >
                  {item.name}
                </button>
              ),
            },
            {
              key: "value",
              header: text.value,
              cell: (item) => (
                <span className="credential-preview">
                  {item.preview || "—"}
                </span>
              ),
            },
            {
              key: "updated",
              header: text.updated,
              cell: (item) => (
                <time dateTime={item.updatedAt}>
                  {formatDateTime(item.updatedAt)}
                </time>
              ),
            },
          ]}
          rowActions={
            canWrite || canDelete
              ? (item) => (
                  <Menu
                    label={text.actions(item.name)}
                    items={[
                      ...(canWrite
                        ? [
                            {
                              key: "edit",
                              label: text.edit,
                              onSelect: () => open(item.name, true),
                            },
                          ]
                        : []),
                      ...(canDelete
                        ? [
                            {
                              key: "delete",
                              label:
                                removing === item.name
                                  ? text.deleting
                                  : text.delete,
                              danger: true,
                              disabled: removing !== undefined,
                              onSelect: () => void remove(item.name, item.etag),
                            },
                          ]
                        : []),
                    ]}
                  />
                )
              : undefined
          }
          empty={
            answer?.ok ? (tags.length ? text.noMatch : text.empty) : undefined
          }
        />
        <Pagination
          position={position}
          next={
            answer?.ok && answer.value.length === position.limit
              ? answer.value.at(-1)?.name
              : undefined
          }
          label={text.pages}
        />
        <p className="admin-feedback" role="status">
          {message}
        </p>
        {opened !== undefined && (
          <ParameterDrawer
            key={opened}
            name={opened}
            editing={editing}
            onEdit={() => setEditing(true)}
            existing={detail?.ok ? detail.value : undefined}
            loading={opened !== "" && detail === undefined}
            error={
              opened !== "" && detail && !detail.ok
                ? errorMessage(detail.error)
                : undefined
            }
            canWrite={canWrite === true}
            onClose={() => setOpened(undefined)}
            onSaved={async (name) => {
              setMessage(text.saved(name));
              setOpened(undefined);
              await refresh();
            }}
            onRefused={() => void refresh()}
          />
        )}
      </section>
    </div>
  );
}

function ParameterDrawer({
  name,
  existing,
  editing,
  onEdit,
  loading,
  error,
  canWrite,
  onClose,
  onSaved,
  onRefused,
}: {
  name: string;
  existing?: Parameter;
  editing: boolean;
  onEdit: () => void;
  loading: boolean;
  error?: string;
  canWrite: boolean;
  onClose: () => void;
  onSaved: (name: string) => Promise<void>;
  onRefused: () => void;
}) {
  const text = useMessages(messages);
  const frame = useRef<HTMLDialogElement>(null);
  const [newName, setNewName] = useState(name);
  const [edited, setEdited] = useState<{ value: string; etag?: string }>();
  const value = edited?.value ?? existing?.value ?? "";
  const [failure, setFailure] = useState("");
  const [busy, setBusy] = useState(false);
  const dirty =
    newName !== name ||
    (edited !== undefined && edited.value !== (existing?.value ?? ""));
  async function save() {
    if (busy || !canWrite) return;
    setBusy(true);
    setFailure("");
    try {
      const result = await putParameter(newName, value, name === "", edited?.etag ?? existing?.etag);
      if (!result.ok) {
        setFailure(errorMessage(result.error));
        // Opening the parameter again then starts from its current value.
        onRefused();
        return;
      }
      await onSaved(newName);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Drawer
      frame={frame}
      title={name ? text.title(name) : text.add}
      dirty={dirty}
      busy={busy}
      onClose={onClose}
    >
      {!editing ? (
        <div className="drawer__b ds-detail">
          {loading && <Note>{text.loadingValue}</Note>}
          {error && <Note error>{error}</Note>}
          {existing && (
            <>
              <Properties
                items={[
                  { label: text.name, value: name },
                  {
                    label: text.updated,
                    value: formatDateTime(existing.updatedAt),
                  },
                ]}
              />
              <pre className="credential-value" aria-label={text.value}>
                {existing.value}
              </pre>
              {canWrite && <Button onClick={onEdit}>{text.edit}</Button>}
            </>
          )}
        </div>
      ) : (
        <form
          className="drawer__b"
          onSubmit={(event) => {
            event.preventDefault();
            void save();
          }}
        >
          {loading && <Note>{text.loadingValue}</Note>}
          {error && <Note error>{error}</Note>}
          <fieldset disabled={busy || loading || Boolean(error)}>
            <div className="fld">
              <label className="fld__k" htmlFor="parameter-name">
                {text.name}
              </label>
              <input
                id="parameter-name"
                value={newName}
                readOnly={name !== "" || !canWrite}
                required
                spellCheck={false}
                onChange={(event) => setNewName(event.target.value)}
              />
              {!name && <span className="fld__n">{text.newNameHint}</span>}
            </div>
            <div className="fld">
              <label className="fld__k" htmlFor="parameter-value">
                {text.value}
              </label>
              <textarea
                id="parameter-value"
                className="drawer__long"
                rows={14}
                spellCheck={false}
                autoComplete="off"
                value={value}
                readOnly={!canWrite}
                onChange={(event) => setEdited({ value: event.target.value, etag: edited?.etag ?? existing?.etag })}
              />
              <span className="fld__n">{text.valueHint}</span>
            </div>
            {failure && <Note error>{failure}</Note>}
            {canWrite && (
              <div className="admin-actions">
                <Button variant="primary" type="submit">
                  {busy ? text.saving : text.save}
                </Button>
              </div>
            )}
          </fieldset>
        </form>
      )}
    </Drawer>
  );
}

const messages = defineMessages({
  en: {
    parameters: "Parameters",
    notMasked: "Values are not masked in logs.",
    add: "Add parameter",
    name: "Name",
    prefix: "Name starts with",
    value: "Value",
    updated: "Updated",
    loading: "Loading parameters…",
    caption: "Configured parameters",
    open: (name: string) => `Open ${name}`,
    actions: (name: string) => `Actions for ${name}`,
    edit: "Edit",
    delete: "Delete",
    deleting: "Deleting…",
    deleteConfirm: (name: string) => `Delete parameter ${name}?`,
    deleted: (name: string) => `Parameter ${name} deleted.`,
    saved: (name: string) => `Parameter ${name} saved.`,
    noMatch: "No matching parameters.",
    empty: "No parameters configured.",
    pages: "Parameter pages",
    title: (name: string) => `Parameter ${name}`,
    loadingValue: "Loading value…",
    newNameHint: "Choose an unused name.",
    valueHint:
      "Plain text, including multiline certificates and known_hosts entries.",
    saving: "Saving…",
    save: "Save parameter",
  },
  fr: {
    parameters: "Paramètres",
    notMasked: "Les valeurs ne sont pas masquées dans les logs.",
    add: "Ajouter un paramètre",
    name: "Nom",
    prefix: "Nom commençant par",
    value: "Valeur",
    updated: "Mis à jour",
    loading: "Chargement des paramètres…",
    caption: "Paramètres configurés",
    open: (name) => `Ouvrir ${name}`,
    actions: (name) => `Actions pour ${name}`,
    edit: "Modifier",
    delete: "Supprimer",
    deleting: "Suppression…",
    deleteConfirm: (name) => `Supprimer le paramètre ${name} ?`,
    deleted: (name) => `Paramètre ${name} supprimé.`,
    saved: (name) => `Paramètre ${name} enregistré.`,
    noMatch: "Aucun paramètre correspondant.",
    empty: "Aucun paramètre configuré.",
    pages: "Pages de paramètres",
    title: (name) => `Paramètre ${name}`,
    loadingValue: "Chargement de la valeur…",
    newNameHint: "Choisissez un nom disponible.",
    valueHint:
      "Texte brut, y compris les certificats sur plusieurs lignes et les entrées known_hosts.",
    saving: "Enregistrement…",
    save: "Enregistrer le paramètre",
  },
});
