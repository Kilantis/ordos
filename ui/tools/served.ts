// Browser tests use a loopback installation for Secure cookies.
// Docker callbacks are covered separately by integration tests.

import { execFileSync } from "node:child_process";
import { accessSync, constants, existsSync, mkdirSync, mkdtempSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join, resolve } from "node:path";

const tools = dirname(fileURLToPath(import.meta.url));
const here = join(tools, "../..");

const connection = {
  ORDOS_INTERFACE_PROJECT: "",
  ORDOS_INTERFACE_PORT: process.env.ORDOS_SERVED_PORT ?? "18108",
  ORDOS_INTERFACE_CALLBACK: "127.0.0.1",
  ORDOS_INTERFACE_BIN: "",
};

let startedHere = false;

function runProjectCommand(command: string): string {
  return execFileSync("bash", [join(tools, "project.sh"), command], {
    encoding: "utf8",
    env: { ...process.env, ...connection },
  }).trim();
}

export async function setup(): Promise<void> {
  mkdirSync(join(here, "tmp"), { recursive: true });
  connection.ORDOS_INTERFACE_PROJECT = mkdtempSync(join(here, "tmp/ui-browser-"));
  if (process.env.ORDOS_SERVED_BIN) {
    connection.ORDOS_INTERFACE_BIN = resolve(process.env.ORDOS_SERVED_BIN);
    for (const command of ["ordosd", "ordos"]) {
      accessSync(join(connection.ORDOS_INTERFACE_BIN, command), constants.X_OK);
    }
  } else {
    execFileSync("bash", [join(here, "run.sh"), "build", "prod"], { stdio: "inherit" });
  }

  const fresh = !existsSync(
    join(connection.ORDOS_INTERFACE_PROJECT, "config.yaml"),
  );

  startedHere = true;
  const output = runProjectCommand("restart");
  const read = /running (\S+) origin=(\S+) operator=(\S+) password=(\S+)/.exec(
    output,
  );
  if (read === null) throw new Error("Unable to read the test server address");
  const [, address, origin, operator, password] = read;
  process.env.ORDOS_SERVED_ADDRESS = address;
  process.env.ORDOS_SERVED_ORIGIN = origin;
  process.env.ORDOS_SERVED_OPERATOR = operator;
  process.env.ORDOS_SERVED_PASSWORD = password;

  if (fresh) {
    execFileSync("node", [join(tools, "seed.mjs")], {
      stdio: "inherit",
      env: { ...process.env, ...connection, ORDOS_SEED_WAIT: "no" },
    });
  }
}

export async function teardown(): Promise<void> {
  if (startedHere) runProjectCommand("stop");
}
