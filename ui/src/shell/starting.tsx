import { useRunNavigationSearch } from "./run-navigation";
import { Button } from "../../../design-system/src/components/Button";
import { useRef, useState } from "react";
import type { FormEvent, ReactElement } from "react";
import { flushSync } from "react-dom";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { listWorkflows, startRun } from "../api/api";
import type { ApiError } from "../api/api";
import { errorMessage } from "../api/errors";
import { Note } from "../parts/note";
import { Choice, Text, TextArea } from "../parts/field";
import { Drawer, confirmDiscard } from "../parts/drawer";
import { useApiQuery } from "./queries";
import { useWorkflowNames, workflowChoice } from "./workflow-names";

// Start at the workflow’s first step. The server validates the element identifier.
export function StartRunDialog({
  workflow: initialWorkflow,
  close,
}: {
  workflow?: string;
  close: () => void;
}): ReactElement {
  const navigate = useNavigate();
  const text = useMessages(messages);
  const runSearch = useRunNavigationSearch();
  const cache = useQueryClient();
  const frame = useRef<HTMLDialogElement>(null);
  const answer = useApiQuery(
    ["published-workflows"],
    listWorkflows,
    () => false,
  );
  const workflows = answer !== undefined && answer.ok ? answer.value : [];
  const names = useWorkflowNames();

  const [selectedWorkflow, setSelectedWorkflow] = useState("");
  const [element, setElement] = useState("");
  const [name, setName] = useState("");
  const [content, setContent] = useState("");
  const [error, setError] = useState<ApiError>();
  const [sending, setSending] = useState(false);
  const dirty =
    selectedWorkflow !== "" || element !== "" || name !== "" || content !== "";

  const workflow =
    selectedWorkflow === ""
      ? (initialWorkflow ?? workflows[0]?.id ?? "")
      : selectedWorkflow;

  async function submit(event: FormEvent): Promise<void> {
    event.preventDefault();
    if (sending) return;
    setError(undefined);
    setSending(true);
    const started = await startRun({
      workflow,
      element,
      name: name === "" ? undefined : name,
      content: content === "" ? undefined : content,
    });
    if (!started.ok) {
      setSending(false);
      setError(started.error);
      return;
    }
    // Refresh run lists before opening the new run.
    void cache.invalidateQueries({ queryKey: ["doing"] });
    void cache.invalidateQueries({ queryKey: ["standing"] });
    void cache.invalidateQueries({ queryKey: ["runs"] });
    flushSync(close);
    await navigate({
      to: "/runs/$run",
      params: { run: started.value.id },
      search: runSearch,
    });
  }

  return (
    <Drawer
      frame={frame}
      busy={sending}
      dirty={dirty}
      onClose={close}
      title={text.title}
    >
      <form className="drawer__b" onSubmit={(event) => void submit(event)}>
        <fieldset disabled={sending}>
          {answer === undefined && <Note>{text.loading}</Note>}
          {answer !== undefined && !answer.ok && (
            <Note error>{errorMessage(answer.error)}</Note>
          )}
          <Choice
            label={text.workflow}
            value={workflow}
            options={workflows.map((one) => one.id)}
            optionLabel={(id) => workflowChoice(id, names)}
            set={setSelectedWorkflow}
          />
          <Text
            label={text.element}
            value={element}
            set={setElement}
            placeholder="change/1841"
            hint={text.elementHint}
            focus
          />
          <Text
            label={text.event}
            value={name}
            set={setName}
            placeholder="opened"
            hint={text.eventHint}
          />
          <TextArea
            label={text.eventBody}
            value={content}
            set={setContent}
            placeholder={text.eventBodyPlaceholder}
            hint={text.eventBodyHint}
          />

          {error !== undefined && (
            <p className="note note--error" role="alert">
              {errorMessage(error)}
            </p>
          )}

          <div className="admin-actions">
            <Button
              variant="primary"
              type="submit"
              disabled={sending || workflow === "" || element.trim() === ""}
            >
              {sending ? text.starting : text.start}
            </Button>
            <Button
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

const messages = defineMessages({
  en: {
    title: "Start a run",
    loading: "Loading workflows…",
    workflow: "Workflow",
    element: "Element",
    elementHint: "Type and ID separated by a slash, for example change/1841.",
    event: "Event",
    eventHint: "Optional event name.",
    eventBody: "Event body",
    eventBodyPlaceholder: "JSON or YAML",
    eventBodyHint: "Stored in the run input before execution.",
    starting: "Starting…",
    start: "Start the run",
    cancel: "Cancel",
  },
  fr: {
    title: "Démarrer un run",
    loading: "Chargement des workflows…",
    workflow: "Workflow",
    element: "Élément",
    elementHint: "Type et ID séparés par une barre oblique, par exemple change/1841.",
    event: "Événement",
    eventHint: "Nom de l'événement, facultatif.",
    eventBody: "Corps de l'événement",
    eventBodyPlaceholder: "JSON ou YAML",
    eventBodyHint: "Enregistré dans l'entrée du run avant l'exécution.",
    starting: "Démarrage…",
    start: "Démarrer le run",
    cancel: "Annuler",
  },
});
