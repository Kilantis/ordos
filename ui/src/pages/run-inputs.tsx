import { useState, type ReactElement } from "react";
import { Link } from "@tanstack/react-router";
import { Disclosure } from "../../../design-system/src/components/Disclosure";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { errorMessage } from "../api/errors";
import {
  filePage,
  inputFiles,
  outputFiles,
  scratchFiles,
  type FileSet,
  type StoredFile,
} from "../api/files";
import {
  runInput,
  runOutputs,
  type Input,
  type Output,
} from "../api/run-inputs";
import { formatBytes, formatDateTime } from "../format";
import { Pagination, usePageCursor } from "../parts/pagination";
import { Note } from "../parts/note";
import { useApiQuery } from "../shell/queries";
import { PreviewPanel } from "./file-panels";
import "./run-inputs.css";

interface RunItems {
  run: string;
  active: boolean;
}

// What started a run. Queued runs may still receive events.
export function RunInputs({ run, active }: RunItems): ReactElement {
  const text = useMessages(messages);
  const answer = useApiQuery(
    ["run-input", run],
    () => runInput(run),
    () => active,
  );
  return (
    <Items
      run={run}
      title={text.inputs}
      empty={text.noInput}
      answer={answer}
      files={inputFiles}
    />
  );
}

// Include discarded outputs so operators can see why later steps could not read them.
export function RunOutputs({ run, active }: RunItems): ReactElement {
  const text = useMessages(messages);
  const answer = useApiQuery(
    ["run-outputs", run],
    () => runOutputs(run),
    () => active,
  );
  return (
    <Items
      run={run}
      title={text.outputs}
      empty={text.noOutput}
      answer={answer}
      files={outputFiles}
    />
  );
}

// Hide this section when the run has no remaining temporary files.
export function RunScratch({ run, active }: RunItems): ReactElement | null {
  const text = useMessages(messages);
  const set = scratchFiles(run);
  const position = usePageCursor(set.path);
  const answer = useApiQuery(
    ["run-scratch", run, position.cursor, position.limit],
    () =>
      filePage(set, { orderBy: "updated", order: "desc" }, position.cursor, position.limit),
    () => active,
  );
  if (!answer || (answer.ok && !position.cursor && answer.value.items.length === 0)) return null;
  return (
    <section className="run-items" aria-label={text.scratch}>
      <h2>{text.scratch}</h2>
      {!answer.ok ? (
        <Note error>{errorMessage(answer.error)}</Note>
      ) : (
        <div className="run-item">
          <FileList set={set} files={answer.value.items} />
        </div>
      )}
      {(position.cursor || (answer.ok && answer.value.nextPageToken)) && (
        <Pagination
          position={position}
          next={answer.ok ? answer.value.nextPageToken : undefined}
        />
      )}
    </section>
  );
}

function Items({
  run,
  title,
  empty,
  answer,
  files,
}: {
  run: string;
  title: string;
  empty: string;
  answer: Awaited<ReturnType<typeof runInput | typeof runOutputs>> | undefined;
  files: (run: string, item: string) => FileSet;
}): ReactElement {
  const text = useMessages(messages);
  return (
    <section className="run-items" aria-label={title}>
      <h2>{title}</h2>
      {!answer ? (
        <Note>{text.loading}</Note>
      ) : !answer.ok ? (
        <Note error>{errorMessage(answer.error)}</Note>
      ) : answer.value.items.length === 0 ? (
        <Note>{empty}</Note>
      ) : (
        <ul>
          {answer.value.items.map((item) => (
            <li key={item.id}>
              <Item run={run} item={item} set={files(run, item.id)} />
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function Item({
  run,
  item,
  set,
}: {
  run: string;
  item: Input | Output;
  set: FileSet;
}): ReactElement {
  const text = useMessages(messages);
  const { origin, data, files } = item;
  return (
    <article className="run-item" aria-label={item.name}>
      <header>
        <strong>{item.name}</strong>
        <span>
          {origin.job && origin.jobRun ? (
            <Link
              to="/runs/$run/attempts/$attempt"
              params={{ run: origin.run ?? run, attempt: origin.jobRun }}
              search={true}
            >
              {origin.step} / {origin.job}
            </Link>
          ) : (
            origin.kind
          )}
        </span>
        {"state" in item && item.state !== "available" && (
          <span title={text.stateDetail(item.state)}>
            {text.state(item.state)}
          </span>
        )}
        {!("state" in item) && item.removed && (
          <span title={text.stateDetail("removed")}>
            {text.state("removed")}
          </span>
        )}
        <time dateTime={item.at}>{formatDateTime(item.at)}</time>
      </header>
      {files.length > 0 && <FileList set={set} files={files} />}
      {data !== undefined && (
        <Disclosure title={text.content}>
          <pre>
            {typeof data === "string" ? data : JSON.stringify(data, null, 2)}
          </pre>
        </Disclosure>
      )}
    </article>
  );
}

function FileList({
  set,
  files,
}: {
  set: FileSet;
  files: StoredFile[];
}): ReactElement {
  const text = useMessages(messages);
  const [shown, setShown] = useState<StoredFile>();
  return (
    <>
      <ul className="run-item__files" aria-label={text.files}>
        {files.map((file) => (
          <li key={file.key}>
            <button
              type="button"
              className="file-name"
              onClick={() => setShown(file)}
            >
              {file.key}
            </button>
            <span>{formatBytes(file.size)}</span>
          </li>
        ))}
      </ul>
      {shown && (
        <PreviewPanel
          set={set}
          file={shown}
          close={() => setShown(undefined)}
        />
      )}
    </>
  );
}

const messages = defineMessages({
  en: {
    inputs: "Inputs",
    outputs: "Outputs",
    loading: "Loading…",
    noInput: "This run has no inputs.",
    noOutput: "No job added an output.",
    scratch: "Temporary files",
    files: "Files",
    content: "Content",
    state: (state: Output["state"]): string =>
      ({
        available: "Available",
        pending: "Pending",
        discarded: "Discarded",
        unretained: "Not retained",
        removed: "Deleted",
      })[state],
    stateDetail: (state: Output["state"]): string =>
      ({
        available: "Later steps can read this output.",
        pending: "Later steps can read this output once the job succeeds.",
        discarded: "The job did not succeed, so later steps cannot read this output.",
        unretained: "The job lacks permission to write outputs, so later steps cannot read this output.",
        removed: "A lifecycle rule deleted the content.",
      })[state],
  },
  fr: {
    inputs: "Entrées",
    outputs: "Sorties",
    loading: "Chargement…",
    noInput: "Ce run n'a rien reçu.",
    noOutput: "Aucun job n'a ajouté de sortie.",
    scratch: "Fichiers temporaires",
    files: "Fichiers",
    content: "Contenu",
    state: (state) =>
      ({
        available: "Disponible",
        pending: "En attente",
        discarded: "Abandonnée",
        unretained: "Non retenue",
        removed: "Supprimée",
      })[state],
    stateDetail: (state) =>
      ({
        available: "Les étapes suivantes la lisent.",
        pending: "Les étapes suivantes la liront si son job réussit.",
        discarded: "Son job n'a pas réussi : aucune étape ne la lit.",
        unretained:
          "Son job n'a pas le droit d'écrire des sorties : aucune étape ne la lit.",
        removed: "Le cycle de vie du projet a supprimé son contenu.",
      })[state],
  },
});
