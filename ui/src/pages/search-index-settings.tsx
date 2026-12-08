import { Properties } from "../../../design-system/src/components/Properties";
import "./settings-sections.css";
import { Button } from "../../../design-system/src/components/Button";
import { formatDateTime } from "../format";
import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { ApiResult } from "../api/http";
import type {
  IndexOverview,
  Patch,
  Settings,
  TextLimits,
} from "../api/contract";
import { changeSettings, settings } from "../api/api";
import {
  knowledgeStatus,
  reindexKnowledge,
  bareKnowledgePermission,
  knowledgeIndexPermission,
} from "../api/knowledge";
import {
  memoryStatus,
  reindexMemories,
  bareMemoriesPermission,
  memoryIndexPermission,
} from "../api/memories";
import { errorMessage } from "../api/errors";
import {
  currentLanguage,
  currentLocale,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { Note } from "../parts/note";
import { Text } from "../parts/field";
import { indexStateLabel } from "./entry-card";
import { useApiQuery } from "../shell/queries";
import { usePermissions } from "../shell/permissions";
import { PageActions } from "../shell/actions";
import { ModeSwitch } from "../parts/mode-switch";
import { ConfigurationSource } from "./configuration-source";
import {
  useConfigurationEditor,
  type ConfigurationEditState,
} from "./configuration-editor";

// Knowledge and memories have separate indexes, status and settings.
export function SearchIndexSettings() {
  const can = usePermissions();
  const cache = useQueryClient();
  const { yaml, showYaml, editStateChanged, guard } = useConfigurationEditor();
  const config = useApiQuery(
    ["settings"],
    settings,
    () => false,
    !can("settings.get"),
  );
  const knowledge = useIndexStatus(
    "knowledge",
    knowledgeStatus,
    !can(knowledgeIndexPermission),
  );
  const memories = useIndexStatus(
    "memories",
    memoryStatus,
    !can(memoryIndexPermission),
  );
  const text = useMessages(messages);
  const names = useMessages(resourceNames);
  return (
    <div className="admin-layout search-index-settings">
      {guard}
      {can("settings.get") === true && (
        <PageActions>
          <ModeSwitch yaml={yaml} show={showYaml} />
        </PageActions>
      )}
      {yaml && (
        <ConfigurationSource
          onEditStateChange={editStateChanged}
          subject="indexing"
          editable={can("settings.update") === true}
          applied={() =>
            void cache.invalidateQueries({ queryKey: ["settings"] })
          }
        />
      )}
      {!yaml && (
        <>
          <IndexCard
            title={text.knowledgeIndex}
            noun={names.knowledgeNoun}
            empty={text.noKnowledge}
            listTo="/knowledge"
            state={knowledge}
            canRead={can(knowledgeIndexPermission)}
            rebuild={() => reindexKnowledge()}
            canRebuild={can(bareKnowledgePermission("reindex")) === true}
          />
          <IndexCard
            title={text.memoryIndex}
            noun={names.memoryNoun}
            empty={text.noMemories}
            listTo="/memories"
            state={memories}
            canRead={can(memoryIndexPermission)}
            rebuild={() => reindexMemories()}
            canRebuild={can(bareMemoriesPermission("reindex")) === true}
          />
          {config && !config.ok && (
            <Note error>{errorMessage(config.error)}</Note>
          )}
          {config?.ok && (
            <SearchPolicy
              onEditStateChange={editStateChanged}
              config={config.value}
              languages={
                knowledge.status?.ok
                  ? knowledge.status.value.engine.languages
                  : undefined
              }
              writable={can("settings.update") === true}
            />
          )}
        </>
      )}
    </div>
  );
}

interface IndexState {
  status?: ApiResult<IndexOverview>;
  setRequest: (request: string) => void;
  refresh: () => void;
}

// useIndexStatus polls one index's overview while it has work in flight.
function useIndexStatus(
  name: string,
  read: (request?: string) => Promise<ApiResult<IndexOverview>>,
  disabled: boolean,
): IndexState {
  const cache = useQueryClient();
  const [request, setRequest] = useState<string>();
  const status = useApiQuery(
    [name + "-status", request],
    () => read(request),
    (answer) =>
      answer.ok &&
      (answer.value.rebuilding ||
        answer.value.request?.state === "pending" ||
        answer.value.counts.some((count) => count.state === "pending")),
    disabled,
  );
  return {
    status,
    setRequest,
    refresh: () =>
      void cache.invalidateQueries({ queryKey: [name + "-status"] }),
  };
}

// IndexCard shows one index's state and its rebuild action. It takes
// resolved data and callbacks; each resource supplies its own.
function IndexCard({
  title,
  noun,
  empty,
  listTo,
  state,
  rebuild,
  canRebuild,
  canRead,
}: {
  title: string;
  noun: string;
  empty: string;
  listTo: "/knowledge" | "/memories";
  state: IndexState;
  rebuild: () => Promise<ApiResult<{ request: string }>>;
  canRebuild: boolean;
  canRead: boolean | undefined;
}) {
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const text = useMessages(messages);
  const status = state.status;
  async function run() {
    if (busy || !window.confirm(text.rebuildConfirm(noun))) return;
    setBusy(true);
    setMessage("");
    try {
      const answer = await rebuild();
      if (!answer.ok) {
        setMessage(errorMessage(answer.error));
        return;
      }
      state.setRequest(answer.value.request);
      state.refresh();
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="card admin-card" aria-label={title}>
      <div className="admin-card__heading">
        <h2>{title}</h2>
        <Button
          variant="outline"
          type="submit"
          disabled={!canRead}
          onClick={() => state.refresh()}
        >
          {text.refresh}
        </Button>
      </div>
      {canRead === undefined ? (
        <Note>{text.loadingPermissions}</Note>
      ) : !canRead ? (
        <Note>{text.noPermission}</Note>
      ) : !status ? (
        <Note>{text.readingStatus}</Note>
      ) : null}
      {status && !status.ok && <Note error>{errorMessage(status.error)}</Note>}
      {status?.ok && (
        <>
          <p>
            {status.value.rebuilding
              ? text.rebuilding
              : status.value.engine.ready
                ? text.ready
                : text.unavailable}
          </p>
          {status.value.engine.error && (
            <Note error>{status.value.engine.error}</Note>
          )}
          <h3>{text.embeddingModel}</h3>
          <Properties
            items={[
              { label: text.model, value: status.value.engine.model || "—" },
              {
                label: text.languages,
                value: status.value.engine.languages?.length ? (
                  <details>
                    <summary>
                      {text.supported(status.value.engine.languages.length)}
                    </summary>
                    <p>{status.value.engine.languages.join(", ")}</p>
                  </details>
                ) : (
                  "—"
                ),
              },
            ]}
          />
          <details>
            <summary>{text.fingerprint}</summary>
            <code>{status.value.engine.fingerprint || "—"}</code>
          </details>
          {status.value.disk && (
            <>
              <h3>{text.diskUsage}</h3>
              <Properties
                items={[
                  {
                    label: text.searchIndex,
                    value: status.value.disk.error
                      ? text.unavailable
                      : bytes(status.value.disk.indexBytes),
                  },
                  {
                    label: text.modelCache,
                    value: status.value.disk.error
                      ? text.unavailable
                      : bytes(status.value.disk.modelBytes),
                  },
                  {
                    label: text.measured,
                    value: formatDateTime(status.value.disk.measuredAt),
                  },
                ]}
              />
            </>
          )}
          {status.value.disk?.error && (
            <Note error>{status.value.disk.error}</Note>
          )}
          <table>
            <caption>{text.entriesAndPassages}</caption>
            <thead>
              <tr>
                <th>{text.state}</th>
                <th>{text.entries}</th>
                <th>{text.passages}</th>
              </tr>
            </thead>
            <tbody>
              {status.value.counts.map((count) => (
                <tr key={count.state}>
                  <td>
                    <Link
                      to={listTo}
                      search={{
                        state:
                          count.state === "excluded" ||
                          count.state === "deleted"
                            ? count.state
                            : "active",
                        indexState: count.state,
                      }}
                    >
                      {indexStateLabel(count.state)}
                    </Link>
                  </td>
                  <td>{count.entries}</td>
                  <td>{count.passages}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {!status.value.counts.length && <Note>{empty}</Note>}
          {status.value.request && (
            <p role="status">
              {text.reindexRequest(status.value.request.id)}{" "}
              {indexStateLabel(status.value.request.state)}
            </p>
          )}
        </>
      )}
      {message && <Note error>{message}</Note>}
      {canRebuild && (
        <Button
          variant="outline"
          type="submit"
          disabled={busy || (status?.ok && status.value.rebuilding)}
          onClick={() => void run()}
        >
          {text.rebuild}
        </Button>
      )}
    </section>
  );
}

type Resource = "knowledge" | "memory";
type NumberSetting = keyof TextLimits | "indexConcurrency";
type Field =
  `${Resource}.${NumberSetting}` | "exchange" | "documentation" | "additional";

const resources: {
  resource: Resource;
  title: ResourceName;
  noun: ResourceName;
  entry: ResourceName;
  entries: ResourceName;
}[] = [
  {
    resource: "knowledge",
    title: "knowledgeTitle",
    noun: "knowledgeNoun",
    entry: "knowledgeEntry",
    entries: "knowledgeEntries",
  },
  {
    resource: "memory",
    title: "memoryTitle",
    noun: "memoryNoun",
    entry: "memoryEntry",
    entries: "memoryEntries",
  },
];

// Memories carry no source, so their reference limit is the only use of the
// source value limit and the source name limit does not apply.
function limitGroups(resource: Resource, entry: string) {
  const text = messages[currentLanguage()];
  const references = text.references(entry);
  return [
    {
      title: text.limits,
      fields: [
        { key: "contentKiB", label: text.contentLimit },
        { key: "titleChars", label: text.titleChars },
        { key: "references", label: references },
        ...(resource === "knowledge"
          ? [
              { key: "sourceNameChars", label: text.sourceNameChars },
              { key: "sourceValueChars", label: text.sourceValueChars },
            ]
          : [{ key: "sourceValueChars", label: text.referenceChars }]),
        { key: "requestKiB", label: text.requestLimit },
      ],
    },
    {
      title: text.searchAndPagination,
      fields: [
        { key: "queryChars", label: text.queryChars },
        { key: "searchResults", label: text.searchResults },
        { key: "searchResponseKiB", label: text.searchResponseLimit },
        { key: "snippetBytes", label: text.excerptSize },
        { key: "contentPageKiB", label: text.contentPageSize },
        { key: "listItems", label: text.listItems },
      ],
    },
  ] as { title: string; fields: { key: keyof TextLimits; label: string }[] }[];
}

function value(config: Settings, field: Field) {
  if (field === "additional") return config.languages.additional.join(", ");
  if (field === "exchange" || field === "documentation")
    return config.languages[field];
  const [resource, setting] = field.split(".") as [Resource, NumberSetting];
  return String(
    setting === "indexConcurrency"
      ? config[`${resource}IndexConcurrency`]
      : config[`${resource}Limits`][setting],
  );
}
function SearchPolicy({
  config,
  languages,
  writable,
  onEditStateChange,
}: {
  onEditStateChange: (state: ConfigurationEditState) => void;
  config: Settings;
  languages?: string[];
  writable: boolean;
}) {
  const cache = useQueryClient();
  const [draft, setDraft] = useState<Partial<Record<Field, string>>>({});
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const text = useMessages(messages);
  const names = useMessages(resourceNames);
  const current = (field: Field) => draft[field] ?? value(config, field);
  const unsupported = languages?.length
    ? [current("documentation"), ...current("additional").split(",")]
        .map((tag) => tag.trim())
        .filter((tag) => {
          if (!tag) return false;
          try {
            return !languages.includes(new Intl.Locale(tag).language);
          } catch {
            return false; // Invalid tags are reported by settings validation.
          }
        })
    : [];
  const set = (field: Field, text: string) =>
    setDraft({ ...draft, [field]: text });
  const entries = Object.entries(draft) as [Field, string][];
  const changed = entries.filter(
    ([field, typed]) => typed !== value(config, field),
  );
  const dirty = changed.length > 0;
  useEffect(
    () => onEditStateChange({ dirty, busy }),
    [dirty, busy, onEditStateChange],
  );
  async function save() {
    if (busy || !writable) return;
    const patch: Patch = {};
    for (const [field, typed] of changed) {
      if (
        field === "exchange" ||
        field === "documentation" ||
        field === "additional"
      ) {
        patch.languages = {
          ...patch.languages,
          [field]:
            field === "additional"
              ? typed.split(/[\s,]+/).filter(Boolean)
              : typed.trim(),
        };
        continue;
      }
      const number = Number(typed);
      if (!Number.isSafeInteger(number) || number < 1) {
        setMessage(text.wholeNumbers);
        return;
      }
      const [resource, setting] = field.split(".") as [Resource, NumberSetting];
      if (setting === "indexConcurrency")
        patch[`${resource}IndexConcurrency`] = number;
      else
        patch[`${resource}Limits`] = {
          ...patch[`${resource}Limits`],
          [setting]: number,
        };
    }
    setBusy(true);
    setMessage("");
    try {
      const answer = await changeSettings(patch);
      if (!answer.ok) {
        setMessage(errorMessage(answer.error));
        return;
      }
      setDraft({});
      setMessage(text.updated);
      await cache.invalidateQueries({ queryKey: ["settings"] });
    } finally {
      setBusy(false);
    }
  }
  return (
    <form
      className="card admin-card entry-editor"
      aria-label={text.searchSettings}
      onSubmit={(event) => {
        event.preventDefault();
        void save();
      }}
    >
      <h2>{text.searchSettings}</h2>
      <p>{text.searchIntro}</p>
      {message && <p role="status">{message}</p>}
      <fieldset disabled={!writable || busy}>
        <fieldset className="settings-section">
          <legend>{text.languages}</legend>
          <div className="settings-fields">
            <Text
              label={text.exchangeLanguage}
              value={current("exchange")}
              set={(text) => set("exchange", text)}
            />
            <Text
              label={text.documentationLanguage}
              value={current("documentation")}
              set={(text) => set("documentation", text)}
            />
            <Text
              label={text.additionalLanguages}
              value={current("additional")}
              set={(text) => set("additional", text)}
              hint={text.languageTags}
            />
          </div>
          {unsupported.length > 0 && (
            <Note>{text.unsupported(unsupported.join(", "))}</Note>
          )}
        </fieldset>
        {resources.map(({ resource, title, noun, entry, entries }) => (
          <div key={resource}>
            <fieldset className="settings-section">
              <legend>{text.indexing(names[title])}</legend>
              <Text
                label={text.concurrentTasks(names[noun])}
                value={current(`${resource}.indexConcurrency`)}
                set={(text) => set(`${resource}.indexConcurrency`, text)}
                hint={text.concurrencyHint(names[entry])}
              />
            </fieldset>
            {limitGroups(resource, names[entry]).map((group) => (
              <fieldset className="settings-section" key={group.title}>
                <legend>{text.groupLegend(names[title], group.title)}</legend>
                <div className="settings-fields">
                  {group.fields.map((one) => (
                    <Text
                      key={one.key}
                      label={one.label}
                      value={current(`${resource}.${one.key}`)}
                      set={(text) => set(`${resource}.${one.key}`, text)}
                    />
                  ))}
                </div>
              </fieldset>
            ))}
            {Number(current(`${resource}.requestKiB`)) <
              Number(current(`${resource}.contentKiB`)) * 6 && (
              <Note>{text.requestLimitWarning(names[entries])}</Note>
            )}
          </div>
        ))}
        {writable && (
          <Button variant="primary" disabled={!changed.length} type="submit">
            {text.save}
          </Button>
        )}
      </fieldset>
    </form>
  );
}
function bytes(size: number) {
  const text = messages[currentLanguage()];
  if (size < 1024) return `${size} ${text.bytes}`;
  const divisor = size < 1024 * 1024 ? 1024 : 1024 * 1024;
  const unit = divisor === 1024 ? text.kib : text.mib;
  return `${(size / divisor).toLocaleString(currentLocale(), { maximumFractionDigits: 1 })} ${unit}`;
}

const messages = defineMessages({
  en: {
    knowledgeIndex: "Knowledge search index",
    memoryIndex: "Memory search index",
    noKnowledge: "No knowledge entries have been published.",
    noMemories: "No memories have been published.",
    rebuildConfirm: (noun: string) =>
      `Rebuild the ${noun} index? Text search remains available while vector search is rebuilt.`,
    refresh: "Refresh index status",
    loadingPermissions: "Loading permissions…",
    noPermission: "You do not have permission to read this index.",
    readingStatus: "Reading index status…",
    rebuilding: "Rebuilding",
    ready: "Ready",
    unavailable: "Unavailable",
    embeddingModel: "Embedding model",
    model: "Model",
    languages: "Languages",
    supported: (count: number) => `${count} supported`,
    fingerprint: "Model fingerprint",
    diskUsage: "Disk usage",
    searchIndex: "Search index",
    modelCache: "Model cache",
    measured: "Measured",
    entriesAndPassages: "Entries and passages",
    state: "State",
    entries: "Entries",
    passages: "Passages",
    reindexRequest: (id: string) => `Reindex request ${id}:`,
    rebuild: "Rebuild search index",
    references: (entry: string) => `References per ${entry}`,
    limits: "Limits",
    contentLimit: "Content limit (KiB)",
    titleChars: "Title characters",
    sourceNameChars: "Source name characters",
    sourceValueChars: "Source ID, version, URL and reference characters",
    referenceChars: "Reference characters",
    requestLimit: "Request limit (KiB, including JSON and metadata)",
    searchAndPagination: "Search and pagination",
    queryChars: "Search query characters",
    searchResults: "Results per search",
    searchResponseLimit: "Search response limit (KiB)",
    excerptSize: "Excerpt size (UTF-8 bytes)",
    contentPageSize: "Content page size (KiB)",
    listItems: "Items per list page",
    wholeNumbers: "Numeric settings must be positive whole numbers.",
    updated: "Search settings updated.",
    searchSettings: "Search settings",
    searchIntro:
      "Language changes apply to new runs. Existing knowledge entries and memories are retained when limits change.",
    exchangeLanguage: "Exchange language",
    documentationLanguage: "Documentation language",
    additionalLanguages: "Additional documentation languages",
    languageTags: "Language tags separated by commas, for example en, fr.",
    unsupported: (languages: string) =>
      `The model does not cover: ${languages}. Knowledge entries and memories in these languages remain available through text search.`,
    indexing: (title: string) => `${title} indexing`,
    concurrentTasks: (noun: string) => `Concurrent ${noun} indexing tasks`,
    concurrencyHint: (entry: string) =>
      `More tasks use more CPU and memory. Each task holds one ${entry} body.`,
    groupLegend: (title: string, group: string) =>
      `${title} ${group.toLowerCase()}`,
    requestLimitWarning: (entries: string) =>
      `Some ${entries} within the content limit may exceed the request limit after JSON escaping and metadata are included.`,
    save: "Save search settings",
    bytes: "B",
    kib: "KiB",
    mib: "MiB",
  },
  fr: {
    knowledgeIndex: "Index de recherche des connaissances",
    memoryIndex: "Index de recherche des mémoires",
    noKnowledge: "Aucune entrée de connaissance n'a été publiée.",
    noMemories: "Aucune mémoire n'a été publiée.",
    rebuildConfirm: (noun) =>
      `Reconstruire l'index des ${noun} ? La recherche textuelle reste disponible pendant la reconstruction de la recherche vectorielle.`,
    refresh: "Actualiser l'état de l'index",
    loadingPermissions: "Chargement des permissions…",
    noPermission: "Vous n'avez pas la permission de lire cet index.",
    readingStatus: "Lecture de l'état de l'index…",
    rebuilding: "Reconstruction en cours",
    ready: "Prêt",
    unavailable: "Indisponible",
    embeddingModel: "Modèle d'embedding",
    model: "Modèle",
    languages: "Langues",
    supported: (count) =>
      count <= 1 ? `${count} prise en charge` : `${count} prises en charge`,
    fingerprint: "Empreinte du modèle",
    diskUsage: "Occupation du disque",
    searchIndex: "Index de recherche",
    modelCache: "Cache du modèle",
    measured: "Date de mesure",
    entriesAndPassages: "Entrées et passages",
    state: "État",
    entries: "Entrées",
    passages: "Passages",
    reindexRequest: (id) => `Demande de réindexation ${id} :`,
    rebuild: "Reconstruire l'index de recherche",
    references: (entry) => `Références par ${entry}`,
    limits: "Limites",
    contentLimit: "Limite de contenu (Kio)",
    titleChars: "Caractères du titre",
    sourceNameChars: "Caractères du nom de la source",
    sourceValueChars:
      "Caractères de l'ID, de la version, de l'URL et de la référence de la source",
    referenceChars: "Caractères de la référence",
    requestLimit: "Limite de requête (Kio, JSON et métadonnées inclus)",
    searchAndPagination: "Recherche et pagination",
    queryChars: "Caractères de la requête de recherche",
    searchResults: "Résultats par recherche",
    searchResponseLimit: "Limite de réponse de recherche (Kio)",
    excerptSize: "Taille de l'extrait (octets UTF-8)",
    contentPageSize: "Taille de page de contenu (Kio)",
    listItems: "Éléments par page de liste",
    wholeNumbers:
      "Les paramètres numériques doivent être des nombres entiers positifs.",
    updated: "Paramètres de recherche mis à jour.",
    searchSettings: "Paramètres de recherche",
    searchIntro:
      "Les changements de langue s'appliquent aux nouveaux runs. Les entrées de connaissance et les mémoires existantes sont conservées quand les limites changent.",
    exchangeLanguage: "Langue d'échange",
    documentationLanguage: "Langue de la documentation",
    additionalLanguages: "Langues de documentation supplémentaires",
    languageTags:
      "Codes de langue séparés par des virgules, par exemple en, fr.",
    unsupported: (languages) =>
      `Le modèle ne couvre pas : ${languages}. Les entrées de connaissance et les mémoires dans ces langues restent disponibles par la recherche textuelle.`,
    indexing: (title) => `Indexation des ${title}`,
    concurrentTasks: (noun) => `Tâches simultanées d'indexation des ${noun}`,
    concurrencyHint: (entry) =>
      `Plus de tâches utilisent plus de CPU et de mémoire. Chaque tâche contient le corps d'une ${entry}.`,
    groupLegend: (title, group) => `${group} des ${title}`,
    requestLimitWarning: (entries) =>
      `Certaines ${entries} dans la limite de contenu peuvent dépasser la limite de requête une fois l'échappement JSON et les métadonnées inclus.`,
    save: "Enregistrer les paramètres de recherche",
    bytes: "o",
    kib: "Kio",
    mib: "Mio",
  },
});

type ResourceName = keyof (typeof resourceNames)["en"];

const resourceNames = defineMessages({
  en: {
    knowledgeTitle: "Knowledge",
    knowledgeNoun: "knowledge",
    knowledgeEntry: "knowledge entry",
    knowledgeEntries: "knowledge entries",
    memoryTitle: "Memories",
    memoryNoun: "memory",
    memoryEntry: "memory",
    memoryEntries: "memories",
  },
  fr: {
    knowledgeTitle: "connaissances",
    knowledgeNoun: "connaissances",
    knowledgeEntry: "entrée de connaissance",
    knowledgeEntries: "entrées de connaissance",
    memoryTitle: "mémoires",
    memoryNoun: "mémoires",
    memoryEntry: "mémoire",
    memoryEntries: "mémoires",
  },
});
