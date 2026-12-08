import { useState } from "react";
import type { MouseEvent, ReactElement } from "react";
import { Link } from "@tanstack/react-router";
import type { JobSummary } from "../api/run-summary";
import { stateName, type DisplayState } from "./pill";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./dots.css";

// Collapse the middle of large job lists; retain the first and last jobs.
const maxVisibleJobs = 8;

const visibleEnds = { first: 2, last: 4 };

const colours: Record<DisplayState, string> = {
  queued: "j-wait",
  paused: "j-wait",
  creating: "j-run",
  starting: "j-run",
  running: "j-run",
  interrupting: "j-wait",
  interrupted: "j-wait",
  succeeded: "j-done",
  failed: "j-fail",
  cancelled: "j-fail",
  visited: "j-todo",
  "not reached": "j-todo",
};

export function Dots({
  run,
  jobs,
}: {
  run: string;
  jobs: JobSummary[];
}): ReactElement {
  const [expanded, setExpanded] = useState(false);
  const succeededCount = jobs.filter((job) => job.state === "succeeded").length;
  const folded = !expanded && jobs.length > maxVisibleJobs;
  const shown = folded ? jobs.slice(0, visibleEnds.first) : jobs;
  const after = folded ? jobs.slice(jobs.length - visibleEnds.last) : [];
  return (
    <span className="dots">
      {shown.map((job) => (
        <JobStatusLink key={job.declared.name} run={run} job={job} />
      ))}
      {folded && (
        <button
          className="fold"
          type="button"
          onClick={(pressed: MouseEvent) => {
            // Do not open the parent run when expanding the job list.
            pressed.preventDefault();
            pressed.stopPropagation();
            setExpanded(true);
          }}
        >
          +{jobs.length - visibleEnds.first - visibleEnds.last}
        </button>
      )}
      {after.map((job) => (
        <JobStatusLink key={job.declared.name} run={run} job={job} />
      ))}
      <span className="of">
        {succeededCount}/{jobs.length}
      </span>
    </span>
  );
}

function JobStatusLink({
  run,
  job,
}: {
  run: string;
  job: JobSummary;
}): ReactElement {
  const text = useMessages(messages);
  const attemptLabel =
    job.attempts.length > 1 ? ` · ${text.attempts(job.attempts.length)}` : "";
  const label = `${job.declared.name} · ${stateName(job.state)}${attemptLabel}`;
  if (job.last === undefined) {
    return <span className="j-todo" title={label} />;
  }
  return (
    <Link
      className={colours[job.state]}
      title={label}
      to="/runs/$run/attempts/$attempt"
      search={true}
      params={{ run, attempt: job.last.id }}
      onClick={(pressed) => pressed.stopPropagation()}
    />
  );
}

const messages = defineMessages({
  en: {
    attempts: (count: number) => `${count} attempts`,
  },
  fr: {
    attempts: (count) => `${count} tentatives`,
  },
});
