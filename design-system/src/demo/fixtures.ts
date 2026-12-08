// Fixtures for the demonstration screens only. They are not exported by the
// library and they define no business rule: the states, roles and durations
// here exist to exercise the components, not to specify ordos or ordos-board.

export interface DemoRun {
  id: string;
  name: string;
  workflow: string;
  state: "running" | "waiting" | "failed" | "succeeded";
  environment: string;
  started: string;
  duration: string;
}

export interface DemoUser {
  id: string;
  name: string;
  email: string;
  role: "administrator" | "editor" | "reader";
  status: "active" | "invited" | "suspended";
  lastSeen: string;
}

const states: DemoRun["state"][] = [
  "running",
  "waiting",
  "failed",
  "succeeded",
];

const runs: DemoRun[] = Array.from({ length: 43 }, (_, index) => ({
  id: `run-${String(index + 1).padStart(3, "0")}`,
  name: `${["Build", "Publish", "Migrate", "Verify"][index % 4]} ${["atlas", "ledger", "gateway"][index % 3]}`,
  workflow: ["release", "nightly", "import"][index % 3],
  state: states[index % 4],
  environment: ["staging", "production", "sandbox"][index % 3],
  started: `2026-09-${String(17 - (index % 12)).padStart(2, "0")} 0${index % 9}:1${index % 10}`,
  duration: `${2 + (index % 17)} min`,
}));

const users: DemoUser[] = [
  {
    id: "u-1",
    name: "Nora Moreau",
    email: "nora@example.org",
    role: "administrator",
    status: "active",
    lastSeen: "2026-09-17",
  },
  {
    id: "u-2",
    name: "Ilan Bertrand",
    email: "ilan@example.org",
    role: "editor",
    status: "active",
    lastSeen: "2026-09-16",
  },
  {
    id: "u-3",
    name: "Sasha Lindqvist-Oyelaran",
    email: "sasha@example.org",
    role: "reader",
    status: "invited",
    lastSeen: "—",
  },
  {
    id: "u-4",
    name: "Mei Tanaka",
    email: "mei@example.org",
    role: "editor",
    status: "suspended",
    lastSeen: "2026-08-30",
  },
  {
    id: "u-5",
    name: "Ousmane Diallo",
    email: "ousmane@example.org",
    role: "reader",
    status: "active",
    lastSeen: "2026-09-15",
  },
  {
    id: "u-6",
    name: "Petra Novák",
    email: "petra@example.org",
    role: "administrator",
    status: "active",
    lastSeen: "2026-09-12",
  },
];

export interface RunQuery {
  search: string;
  states: string[];
  environment?: string;
  page: number;
  pageSize: number;
}

export interface Page<Row> {
  rows: Row[];
  hasPrevious: boolean;
  hasNext: boolean;
}

/** Stands in for a cursor endpoint: it answers one page and says whether more
 *  exist. It returns no total, like the collections it imitates. */
export function queryRuns(query: RunQuery): Page<DemoRun> {
  const matching = runs.filter((run) => {
    if (
      query.search !== "" &&
      !run.name.toLowerCase().includes(query.search.toLowerCase())
    )
      return false;
    if (query.states.length > 0 && !query.states.includes(run.state))
      return false;
    if (
      query.environment !== undefined &&
      run.environment !== query.environment
    )
      return false;
    return true;
  });
  const start = (query.page - 1) * query.pageSize;
  return {
    rows: matching.slice(start, start + query.pageSize),
    hasPrevious: query.page > 1,
    hasNext: start + query.pageSize < matching.length,
  };
}

export interface UserQuery {
  search: string;
  sort: { field: string; direction: "asc" | "desc" };
}

/** Stands in for an endpoint that sorts server-side on name and role. */
export function queryUsers({ search, sort }: UserQuery): Page<DemoUser> {
  const matching = users.filter(
    (user) =>
      search === "" ||
      user.name.toLowerCase().includes(search.toLowerCase()) ||
      user.email.toLowerCase().includes(search.toLowerCase()),
  );
  const ordered = [...matching].sort((a, b) => {
    const field = sort.field === "role" ? "role" : "name";
    const order = a[field].localeCompare(b[field]);
    return sort.direction === "asc" ? order : -order;
  });
  return { rows: ordered, hasPrevious: false, hasNext: false };
}

export const runStateLabels: Record<DemoRun["state"], string> = {
  running: "Running",
  waiting: "Waiting for approval",
  failed: "Failed",
  succeeded: "Succeeded",
};

export const roleLabels: Record<DemoUser["role"], string> = {
  administrator: "Administrator",
  editor: "Editor",
  reader: "Reader",
};
