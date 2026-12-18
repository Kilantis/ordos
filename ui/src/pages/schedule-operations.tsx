import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { Card } from "../../../design-system/src/components/Card";
import {
  currentLocale,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { readSchedule, scheduleHistory, setSchedulePaused } from "../api/api";
import { errorMessage } from "../api/errors";
import { Choice } from "../parts/field";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { usePermissions } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import "./schedule-operations.css";

export function ScheduleOperations({
  endpoint,
  names,
}: {
  endpoint: string;
  names: string[];
}) {
  const text = useMessages(messages);
  const [selected, setSelected] = useState("");
  const trigger = names.includes(selected) ? selected : names[0];
  if (!trigger) return null;
  return (
    <Card title={text.title} className="schedule-operations">
      {names.length > 1 && (
        <Choice
          label={text.schedule}
          options={names}
          value={trigger}
          set={setSelected}
        />
      )}
      <ScheduleDetail key={trigger} endpoint={endpoint} trigger={trigger} />
    </Card>
  );
}

function ScheduleDetail({ endpoint, trigger }: { endpoint: string; trigger: string }) {
  const text = useMessages(messages);
  const can = usePermissions();
  const client = useQueryClient();
  const key = ["schedule-status", endpoint, trigger] as const;
  const answer = useApiQuery(key, () => readSchedule(endpoint, trigger), (result) => result.ok);
  const [changing, setChanging] = useState(false);
  const [failure, setFailure] = useState("");

  async function changePaused(paused: boolean) {
    setChanging(true);
    setFailure("");
    try {
      const result = await setSchedulePaused(endpoint, trigger, paused);
      if (!result.ok) {
        setFailure(errorMessage(result.error));
        return;
      }
      await client.cancelQueries({ queryKey: key });
      client.setQueryData(key, result);
      void client.invalidateQueries({ queryKey: ["schedule-history", endpoint, trigger] });
    } finally {
      setChanging(false);
    }
  }

  if (!answer) return <Note>{text.loading}</Note>;
  if (!answer.ok) return <Note error>{errorMessage(answer.error)}</Note>;
  const status = answer.value;
  return (
    <>
      <dl className="schedule-details">
        <dt>{text.next}</dt>
        <dd>
          {status.nextAt ? (
            <ScheduleTime at={status.nextAt} timezone={status.timezone} />
          ) : status.paused ? text.paused : text.noNext}
        </dd>
        <dt>{text.timezone}</dt>
        <dd>{status.timezone}</dd>
        <dt>{text.element}</dt>
        <dd><code>{status.element}</code></dd>
        <dt>{text.subscribers}</dt>
        <dd>
          {status.subscribers.length === 0
            ? text.noSubscribers
            : status.subscribers
                .map(({ workflow, step }) => step ? `${workflow} · ${step}` : workflow)
                .join(", ")}
        </dd>
      </dl>
      {can("schedules.state.update") === true && (
        <Button
          type="button"
          variant="outline"
          disabled={changing}
          onClick={() => void changePaused(!status.paused)}
        >
          {status.paused ? text.resume : text.pause}
        </Button>
      )}
      {failure && <Note error>{failure}</Note>}
      {can("schedules.history.list") === true && (
        <ScheduleHistory endpoint={endpoint} trigger={trigger} />
      )}
    </>
  );
}

function ScheduleHistory({ endpoint, trigger }: { endpoint: string; trigger: string }) {
  const text = useMessages(messages);
  const position = usePageCursor(JSON.stringify([endpoint, trigger]), 20);
  const answer = useApiQuery(
    ["schedule-history", endpoint, trigger, position.limit, position.cursor],
    () => scheduleHistory(endpoint, trigger, position),
    (result) =>
      result.ok &&
      (position.page === 1 ||
        result.value.items.some((item) =>
          item.deliveries.some(({ status }) => status === "pending" || status === "retrying"),
        )),
  );
  return (
    <>
      <h3>{text.history}</h3>
      {!answer ? <Note>{text.loading}</Note> : !answer.ok ? (
        <Note error>{errorMessage(answer.error)}</Note>
      ) : (
        <>
          {answer.value.items.length === 0 ? <Note>{text.empty}</Note> : (
            <ul className="schedule-history">
              {answer.value.items.map((item) => (
                <li key={item.id}>
                  <ScheduleTime at={item.scheduledAt} timezone={item.timezone} />
                  {" · "}
                  <code>{item.element.type}/{item.element.id}</code>
                  {item.deliveries.length === 0 ? <p>{text.noSubscribers}</p> : (
                    <ul>
                      {item.deliveries.map((delivery) => (
                        <li key={delivery.workflow}>
                          <code>{delivery.workflow}</code>
                          {delivery.step && <> · <code>{delivery.step}</code></>}
                          {" · "}{text[delivery.status]}
                          {delivery.run && (
                            <> · <Link to="/runs/$run" params={{ run: delivery.run }} search={{}}>{delivery.run}</Link></>
                          )}
                          {delivery.reason && <> · {delivery.reason}</>}
                        </li>
                      ))}
                    </ul>
                  )}
                </li>
              ))}
            </ul>
          )}
          {(position.page > 1 || answer.value.next) && (
            <Pagination position={position} next={answer.value.next} rowCount={answer.value.items.length} />
          )}
        </>
      )}
    </>
  );
}

function ScheduleTime({ at, timezone }: { at: string; timezone: string }) {
  const date = new Date(at);
  let shown = at;
  try {
    shown = new Intl.DateTimeFormat(currentLocale(), {
      timeZone: timezone,
      timeZoneName: "shortOffset",
      year: "numeric",
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
      hourCycle: "h23",
    }).format(date);
  } catch {
    // The browser's time-zone data can differ from the server's.
  }
  return <time dateTime={at}>{shown}</time>;
}

const messages = defineMessages({
  en: {
    title: "Workflow schedule",
    schedule: "Schedule",
    next: "Next occurrence",
    timezone: "Time zone",
    element: "Element",
    subscribers: "Subscribers",
    noSubscribers: "No subscribers",
    noNext: "No upcoming occurrence",
    paused: "Paused",
    pause: "Pause schedule",
    resume: "Resume schedule",
    history: "Occurrence history",
    empty: "No recorded occurrences",
    loading: "Loading schedule information…",
    pending: "Pending",
    retrying: "Retrying",
    admitted: "Run admitted",
    refused: "Refused",
  },
  fr: {
    title: "Programmation du workflow",
    schedule: "Programmation",
    next: "Prochaine échéance",
    timezone: "Fuseau horaire",
    element: "Élément",
    subscribers: "Abonnés",
    noSubscribers: "Aucun abonné",
    noNext: "Aucune échéance à venir",
    paused: "En pause",
    pause: "Mettre en pause",
    resume: "Reprendre la programmation",
    history: "Historique des échéances",
    empty: "Aucune échéance enregistrée",
    loading: "Chargement de la programmation…",
    pending: "En attente",
    retrying: "Nouvelle tentative prévue",
    admitted: "Run admis",
    refused: "Refusé",
  },
});
