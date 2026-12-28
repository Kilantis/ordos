import { Properties } from "../../../design-system/src/components/Properties";
import "./settings-sections.css";
import { Button } from "../../../design-system/src/components/Button";
import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { Patch, Settings } from "../api/contract";
import { changeSettings, settings } from "../api/api";
import { rebuildSearchIndex, searchIndex } from "../api/entries";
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
import { useAllowed } from "../shell/permissions";
import { PageActions } from "../shell/actions";
import { ModeSwitch } from "../parts/mode-switch";
import { ConfigurationSource } from "./configuration-source";
import {
  useConfigurationEditor,
  type ConfigurationEditState,
} from "./configuration-editor";

export function SearchIndexSettings() {
  const can = useAllowed();
  const cache = useQueryClient();
  const { yaml, showYaml, editStateChanged, guard } = useConfigurationEditor();
  const config = useApiQuery(
    ["settings"],
    settings,
    () => false,
    !can("read-settings"),
  );
  const index = useIndexOverview();
  return (
    <div className="admin-layout search-index-settings">
      {guard}
      {can("read-settings") === true && (
        <PageActions>
          <ModeSwitch yaml={yaml} show={showYaml} />
        </PageActions>
      )}
      {yaml && (
        <ConfigurationSource
          onEditStateChange={editStateChanged}
          subject="indexing"
          editable={can("update-settings") === true}
          applied={() =>
            void cache.invalidateQueries({ queryKey: ["settings"] })
          }
        />
      )}
      {!yaml && (
        <>
          <IndexCard index={index} />
          {config && !config.ok && (
            <Note error>{errorMessage(config.error)}</Note>
          )}
          {config?.ok && (
            <SearchPolicy
              onEditStateChange={editStateChanged}
              config={config.value}
              languages={
                index.status?.ok
                  ? index.status.value.engine.languages
                  : undefined
              }
              writable={can("update-settings") === true}
            />
          )}
        </>
      )}
    </div>
  );
}

// The index's overview, polled while it has work in flight.
function useIndexOverview() {
  const can = useAllowed();
  const cache = useQueryClient();
  const allowed = can("read-search-index");
  const [request, setRequest] = useState<string>();
  const status = useApiQuery(
    ["search-index", request],
    () => searchIndex(request),
    (answer) =>
      answer.ok &&
      answer.value.engine.available &&
      (answer.value.rebuilding ||
        answer.value.request?.state === "pending" ||
        answer.value.counts.some((count) => count.state === "pending")),
    !allowed,
  );
  return {
    allowed,
    status,
    setRequest,
    refresh: () =>
      void cache.invalidateQueries({ queryKey: ["search-index"] }),
  };
}

function IndexCard({
  index: { allowed, status, setRequest, refresh },
}: {
  index: ReturnType<typeof useIndexOverview>;
}) {
  const can = useAllowed();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const text = useMessages(messages);
  async function rebuild() {
    if (busy || !window.confirm(text.rebuildConfirm)) return;
    setBusy(true);
    setMessage("");
    try {
      const answer = await rebuildSearchIndex();
      if (!answer.ok) {
        setMessage(errorMessage(answer.error));
        return;
      }
      setRequest(answer.value.request);
      refresh();
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="card admin-card" aria-label={text.title}>
      <div className="admin-card__heading">
        <h2>{text.title}</h2>
        {can("rebuild-search-index") && (
          <Button
            variant="outline"
            type="submit"
            disabled={busy || (status?.ok && status.value.rebuilding)}
            onClick={() => void rebuild()}
          >
            {text.rebuild}
          </Button>
        )}
        <Button
          variant="outline"
          type="submit"
          disabled={!allowed}
          onClick={refresh}
        >
          {text.refresh}
        </Button>
      </div>
      {allowed === undefined ? (
        <Note>{text.loadingPermissions}</Note>
      ) : !allowed ? (
        <Note>{text.noPermission}</Note>
      ) : !status ? (
        <Note>{text.readingStatus}</Note>
      ) : null}
      {status && !status.ok && <Note error>{errorMessage(status.error)}</Note>}
      {status?.ok && (
        <>
          <p>
            {status.value.engine.available && status.value.rebuilding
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
          <h3>{text.diskUsage}</h3>
          <Properties
            items={[
              {
                label: text.embeddings,
                value: bytes(status.value.disk.indexBytes),
              },
              {
                label: text.modelCache,
                value: bytes(status.value.disk.modelBytes),
              },
            ]}
          />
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
                    {indexStateLabel(count.state)}
                  </td>
                  <td>{count.entries}</td>
                  <td>{count.passages}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {!status.value.counts.length && <Note>{text.empty}</Note>}
          {status.value.request && (
            <p role="status">
              {text.reindexRequest(status.value.request.id)}{" "}
              {indexStateLabel(status.value.request.state)}
            </p>
          )}
        </>
      )}
      {message && <Note error>{message}</Note>}
    </section>
  );
}

const languageFields = ["exchange", "documentation", "additional"] as const;
const numberFields = [
  "memoryEntryKiB",
  "knowledgeEntryKiB",
  "indexConcurrency",
] as const;
type LanguageField = (typeof languageFields)[number];
type NumberField = (typeof numberFields)[number];
type Field = LanguageField | NumberField;

const isLanguage = (field: Field): field is LanguageField =>
  languageFields.some((one) => one === field);

function value(config: Settings, field: Field): string {
  if (!isLanguage(field)) return String(config[field]);
  const languages = config.languages[field];
  return Array.isArray(languages) ? languages.join(", ") : languages;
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
      if (isLanguage(field)) {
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
      patch[field] = number;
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
      className="card admin-card"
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
        <fieldset className="settings-section">
          <legend>{text.limits}</legend>
          <div className="settings-fields">
            <Text
              label={text.memorySize}
              value={current("memoryEntryKiB")}
              set={(text) => set("memoryEntryKiB", text)}
              hint={text.memorySizeHint}
              inputMode="numeric"
            />
            <Text
              label={text.knowledgeSize}
              value={current("knowledgeEntryKiB")}
              set={(text) => set("knowledgeEntryKiB", text)}
              inputMode="numeric"
            />
            <Text
              label={text.concurrency}
              value={current("indexConcurrency")}
              set={(text) => set("indexConcurrency", text)}
              hint={text.concurrencyHint}
              inputMode="numeric"
            />
          </div>
        </fieldset>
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
    title: "Search index",
    empty: "There is no memory and no knowledge to index yet.",
    rebuildConfirm:
      "Rebuild the search index? Until it is rebuilt, a search by meaning misses the entries not indexed yet.",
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
    embeddings: "Stored embeddings",
    modelCache: "Model cache",
    entriesAndPassages: "Entries and passages",
    state: "State",
    entries: "Entries",
    passages: "Passages",
    reindexRequest: (id: string) => `Reindex request ${id}:`,
    rebuild: "Rebuild search index",
    limits: "Limits",
    memorySize: "Size of a memory (KiB)",
    memorySizeHint: "Short memories are easier for jobs to find and to read.",
    knowledgeSize: "Size of a knowledge entry (KiB)",
    concurrency: "Entries indexed at once",
    concurrencyHint: "More entries at once use more CPU and memory.",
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
    save: "Save search settings",
    bytes: "B",
    kib: "KiB",
    mib: "MiB",
  },
  fr: {
    title: "Index de recherche",
    empty: "Il n'y a encore ni mémoire ni connaissance à indexer.",
    rebuildConfirm:
      "Reconstruire l'index de recherche ? D'ici la fin, une recherche par sens ignore les entrées pas encore indexées.",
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
    embeddings: "Vecteurs enregistrés",
    modelCache: "Cache du modèle",
    entriesAndPassages: "Entrées et passages",
    state: "État",
    entries: "Entrées",
    passages: "Passages",
    reindexRequest: (id) => `Demande de réindexation ${id} :`,
    rebuild: "Reconstruire l'index de recherche",
    limits: "Limites",
    memorySize: "Taille d'une mémoire (Kio)",
    memorySizeHint:
      "Des mémoires courtes sont plus faciles à trouver et à lire pour les jobs.",
    knowledgeSize: "Taille d'une connaissance (Kio)",
    concurrency: "Entrées indexées en même temps",
    concurrencyHint:
      "Plus d'entrées en même temps utilisent plus de CPU et de mémoire.",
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
    save: "Enregistrer les paramètres de recherche",
    bytes: "o",
    kib: "Kio",
    mib: "Mio",
  },
});
