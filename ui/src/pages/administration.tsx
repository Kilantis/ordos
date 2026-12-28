import { AuditSettings } from "./audit-settings";
import { LifecycleSettings } from "./lifecycle-settings";
import { SearchIndexSettings } from "./search-index-settings";
import { Link } from "@tanstack/react-router";
import type { ReactElement } from "react";
import type { ProjectStatus } from "../api/api";
import { projectStatus, runCounts } from "../api/api";
import { errorMessage } from "../api/errors";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { Note } from "../parts/note";
import { useApiQuery } from "../shell/queries";
import { useAllowed } from "../shell/permissions";
import "./administration.css";
import { Execution, InstallationCheck, Scheduling } from "./execution-settings";
import { ConfigurationTransfer } from "./configuration-transfer";

export type AdminSection =
  | "overview"
  | "execution"
  | "access"
  | "search-index"
  | "lifecycle"
  | "audit";

// The sidebar routes to each section directly; the page adds no navigation of
// its own. "access" is kept because links to it exist: it only says where
// accounts and credentials moved.
export function Administration({
  section,
}: {
  section: AdminSection;
}): ReactElement {
  const answer = useApiQuery(
    ["standing"],
    projectStatus,
    () => true,
    section !== "overview",
  );
  const text = useMessages(messages);
  return (
    <div className="administration">
      {section === "search-index" ? (
        <SearchIndexSettings />
      ) : section === "execution" ? (
        <Execution />
      ) : section === "lifecycle" ? (
        <LifecycleSettings />
      ) : section === "audit" ? (
        <AuditSettings />
      ) : section === "access" ? (
        <Moved />
      ) : (
        <>
          {answer === undefined && <Note>{text.reading}</Note>}
          {answer !== undefined && !answer.ok && (
            <Note error>{errorMessage(answer.error)}</Note>
          )}
          {answer?.ok && <Installation status={answer.value} />}
        </>
      )}
    </div>
  );
}

// Status, admission and the installation check: what an operator looks at to
// decide whether ordos is healthy and taking work.
function Installation({ status }: { status: ProjectStatus }): ReactElement {
  const can = useAllowed();
  const shortcutsAllowed = can("list-runs") === true;
  const counts = useApiQuery(
    ["counted"],
    runCounts,
    () => true,
    !shortcutsAllowed || !can("query-run-statistics"),
  );
  const unavailable = status.components.filter((component) => !component.up);
  const text = useMessages(messages);
  return (
    <div className="admin-layout">
      <section className="card admin-card" aria-labelledby="installation-title">
        <div className="admin-card__heading">
          <div>
            <h2 id="installation-title">{text.health}</h2>
          </div>
          <span
            className={`pill pill--${unavailable.length ? "stop" : status.components.length ? "done" : "flat"}`}
          >
            {unavailable.length
              ? text.needsAttention
              : status.components.length
                ? text.available
                : text.unknown}
          </span>
        </div>
        <dl className="admin-components">
          {status.components.map((component) => (
            <div key={component.name}>
              <dt>{component.name}</dt>
              <dd className={component.up ? "admin-ok" : "admin-fault"}>
                {component.up ? text.available : text.unavailable}
              </dd>
            </div>
          ))}
        </dl>
        {status.components.length === 0 && <p>{text.noHealth}</p>}
      </section>
      {can("start-selftest") === true && <InstallationCheck />}
      <Scheduling status={status} />
      <section className="card admin-card" aria-labelledby="capacity-title">
        <h2 id="capacity-title">{text.capacity}</h2>
        <div className="admin-capacity">
          <strong>{status.jobsRunning}</strong>
          <span>{text.jobsInUse(status.capacity)}</span>
        </div>
        <progress
          aria-label={text.capacityInUse}
          value={status.jobsRunning}
          max={Math.max(1, status.capacity)}
        />
        <p>{status.paused ? text.standby : text.accepting}</p>
        {can("read-settings") && (
          <Link
            className="admin-text-link"
            to="/administration"
            search={{ section: "execution" }}
          >
            {text.changeSettings} <span aria-hidden="true">→</span>
          </Link>
        )}
      </section>
      {can("read-settings") === true && <ConfigurationTransfer />}
      {shortcutsAllowed && (
        <section
          className="card admin-card admin-wide"
          aria-labelledby="attention-title"
        >
          <h2 id="attention-title">{text.shortcuts}</h2>
          <div className="admin-shortcuts">
            {(["failed", "queued", "paused"] as const).map((state) => (
              <Link key={state} to="/runs" search={{ state: state }}>
                <span>
                  {text[shortcuts[state].title]}
                  <small>{text[shortcuts[state].detail]}</small>
                </span>
                <strong>
                  {counts === undefined || !counts.ok
                    ? "—"
                    : (counts.value[state] ?? 0)}{" "}
                  ↗
                </strong>
              </Link>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}

function Moved(): ReactElement {
  const text = useMessages(messages);
  return (
    <div className="admin-layout admin-layout--one">
      <section className="card admin-card admin-wide" aria-label={text.access}>
        <h2>{text.movedTitle}</h2>
        <p>{text.moved}</p>
        <Link className="admin-text-link" to="/iam/users">
          {text.users} <span aria-hidden="true">→</span>
        </Link>
      </section>
    </div>
  );
}

const shortcuts = {
  failed: { title: "failedRuns", detail: "failedDetail" },
  queued: { title: "queuedRuns", detail: "queuedDetail" },
  paused: { title: "pausedRuns", detail: "pausedDetail" },
} as const;

const messages = defineMessages({
  en: {
    reading: "Reading the installation.",
    health: "Installation health",
    needsAttention: "Needs attention",
    available: "Available",
    unavailable: "Unavailable",
    unknown: "Unknown",
    noHealth: "No component health has been reported.",
    capacity: "Execution capacity",
    jobsInUse: (capacity: number) => `/ ${capacity} jobs in use`,
    capacityInUse: "Job capacity in use",
    standby: "Admission is on standby. Active jobs can finish.",
    accepting: "ordos is accepting work.",
    changeSettings: "Change execution settings",
    shortcuts: "Operator shortcuts",
    failedRuns: "Failed runs",
    failedDetail: "Inspect the step and the failure reason",
    queuedRuns: "Queued runs",
    queuedDetail: "Review work waiting to start",
    pausedRuns: "Paused runs",
    pausedDetail: "Review before resuming execution",
    access: "Access",
    movedTitle: "Access has its own pages",
    moved:
      "Accounts, their role assignments and the built-in roles are under identity and access. Secrets and registry credentials are under credentials. Signing keys have a page of their own.",
    users: "Users",
  },
  fr: {
    reading: "Lecture de l'installation.",
    health: "Santé de l'installation",
    needsAttention: "Attention requise",
    available: "Disponible",
    unavailable: "Indisponible",
    unknown: "Inconnu",
    noHealth: "Aucun état de santé de composant n'a été signalé.",
    capacity: "Capacité d'exécution",
    jobsInUse: (capacity) => `/ ${capacity} jobs utilisés`,
    capacityInUse: "Capacité de jobs utilisée",
    standby: "L'admission est en veille. Les jobs actifs peuvent se terminer.",
    accepting: "ordos accepte du travail.",
    changeSettings: "Modifier les paramètres d'exécution",
    shortcuts: "Raccourcis opérateur",
    failedRuns: "Runs en échec",
    failedDetail: "Examiner l'étape et la raison de l'échec",
    queuedRuns: "Runs en attente",
    queuedDetail: "Examiner le travail en attente de démarrage",
    pausedRuns: "Runs en pause",
    pausedDetail: "Examiner avant de reprendre l'exécution",
    access: "Accès",
    movedTitle: "L'accès a ses propres pages",
    moved:
      "Les comptes, leurs attributions de rôles et les rôles intégrés se trouvent sous identité et accès. Les secrets et les identifiants de registre se trouvent sous identifiants. Les clés de signature ont leur propre page.",
    users: "Utilisateurs",
  },
});
