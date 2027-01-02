// Integration tests use a disposable server that runs jobs in a local cluster.
import { execFileSync } from "node:child_process";
import { existsSync, mkdtempSync, mkdirSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const tools = dirname(fileURLToPath(import.meta.url));
const here = join(tools, "../..");
const project = join(tools, "project.sh");

let startedHere = false;

function runProjectCommand(command: string): string {
  return execFileSync("bash", [project, command], { encoding: "utf8" }).trim();
}

export async function setup(): Promise<void> {
  mkdirSync(join(here, "tmp"), { recursive: true });
  process.env.ORDOS_INTERFACE_PROJECT ??= mkdtempSync(
    join(here, "tmp/ui-integration-"),
  );
  process.env.ORDOS_INTERFACE_PORT ??= "18109";
  // An explicit prebuilt directory supports repeated UI-only verification.
  // CI and ordinary runs still compile the checkout by default.
  if (process.env.ORDOS_INTERFACE_BIN === undefined) {
    // Compile the checkout under test; an existing development binary may be stale.
    const binaries = join(process.env.ORDOS_INTERFACE_PROJECT, "build/bin");
    const workers = join(binaries, "../workers");
    mkdirSync(workers, { recursive: true });
    mkdirSync(binaries, { recursive: true });
    const arch = execFileSync("go", ["env", "GOARCH"], {
      encoding: "utf8",
    }).trim();
    mkdirSync(join(workers, `linux-${arch}`), { recursive: true });
    for (const command of ["ordosd", "ordos", "ordosw"]) {
      const name = command === "ordosw" ? `linux-${arch}/ordosw` : command;
      execFileSync(
        "go",
        [
          "build",
          "-o",
          join(command === "ordosw" ? workers : binaries, name),
          `./cmd/${command}`,
        ],
        {
          cwd: here,
          stdio: "pipe",
          env:
            command === "ordosw"
              ? { ...process.env, GOOS: "linux", CGO_ENABLED: "0" }
              : process.env,
        },
      );
    }
    process.env.ORDOS_INTERFACE_BIN = binaries;
  }
  const fresh = !existsSync(
    join(process.env.ORDOS_INTERFACE_PROJECT, "config.yaml"),
  );
  startedHere = runProjectCommand("status") === "stopped";
  const output = runProjectCommand("start");
  const connection =
    /running (\S+) origin=(\S+) operator=(\S+) password=(\S+)/.exec(output);
  if (connection === null) {
    throw new Error("Unable to read the test server address");
  }
  const [, address, origin, operator, password] = connection;
  process.env.ORDOS_INTERFACE_ADDRESS = address;
  process.env.ORDOS_INTERFACE_ORIGIN = origin;
  process.env.ORDOS_INTERFACE_OPERATOR = operator;
  process.env.ORDOS_INTERFACE_PASSWORD = password;

  if (fresh) {
    execFileSync("node", [join(tools, "seed.mjs")], { stdio: "inherit" });
  }

  const answer = await fetch(address + "/api/v1/auth/login", {
    method: "POST",
    headers: { Origin: origin, "Content-Type": "application/json" },
    body: JSON.stringify({ id: operator, password }),
  });
  if (!answer.ok) {
    throw new Error(
      `ordos would not sign the tests in: ${await answer.text()}`,
    );
  }
  const session = answer.headers
    .getSetCookie()
    .map((set) => set.split(";")[0])
    .find((pair) => pair.startsWith("__Host-"));
  if (session === undefined)
    throw new Error("the sign-in set no session cookie");
  process.env.ORDOS_INTERFACE_SESSION = session;
  process.env.ORDOS_INTERFACE_CSRF =
    ((await answer.json()) as { csrf?: string }).csrf ?? "";
}

export async function teardown(): Promise<void> {
  if (startedHere) runProjectCommand("stop");
}
