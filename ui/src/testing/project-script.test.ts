import { execFileSync, spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, mkdirSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { expect, test } from "vitest";

test("failed startup stops the process before discarding its PID", () => {
  const work = mkdtempSync(join(tmpdir(), "ordos-script-"));
  try {
    mkdirSync(join(work, "bin"));
    writeFileSync(join(work, "config.yaml"), "");
    // No server or sockets: the executable exits immediately; shell functions
    // simulate a still-running process whose health check never succeeds.
    writeFileSync(join(work, "bin/ordosd"), "#!/bin/sh\nexit 0\n", { mode: 0o700 });
    execFileSync("bash", ["-c", `
      source "$1" status >/dev/null
      stopped=no
      running() { [ -f "$work/server.pid" ] && [ "$stopped" = no ]; }
      binaries() { :; }
      open_store() { :; }
      open_cluster() { :; }
      curl() { SECONDS=$((SECONDS + 61)); return 1; }
      kill() { stopped=yes; touch "$work/stopped"; }
      sleep() { :; }
      if start; then exit 9; fi
      [ ! -f "$work/server.pid" ]
    `, "review", join(process.cwd(), "tools/project.sh")], {
      encoding: "utf8",
      env: { ...process.env, ORDOS_INTERFACE_PROJECT: work, ORDOS_INTERFACE_BIN: work },
      stdio: ["ignore", "pipe", "pipe"],
    });
    expect(existsSync(join(work, "stopped"))).toBe(true);
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
});

test("stop retains the PID when the process does not exit", () => {
  const work = mkdtempSync(join(tmpdir(), "ordos-script-"));
  try {
    writeFileSync(join(work, "server.pid"), "12345");
    execFileSync("bash", ["-c", `
      source "$1" status >/dev/null
      running() { return 0; }
      kill() { :; }
      sleep() { SECONDS=$((SECONDS + 11)); }
      if stop; then exit 9; fi
    `, "review", join(process.cwd(), "tools/project.sh")], {
      env: { ...process.env, ORDOS_INTERFACE_PROJECT: work, ORDOS_INTERFACE_BIN: work },
      stdio: ["ignore", "pipe", "pipe"],
    });
    expect(existsSync(join(work, "server.pid"))).toBe(true);
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
});

test("reset refuses a directory without a project", () => {
  const work = mkdtempSync(join(tmpdir(), "ordos-script-"));
  try {
    writeFileSync(join(work, "notes"), "keep");
    const result = spawnSync("bash", ["tools/project.sh", "reset"], {
      env: { ...process.env, ORDOS_INTERFACE_PROJECT: work, ORDOS_INTERFACE_BIN: work },
      encoding: "utf8",
    });
    expect(result.status).not.toBe(0);
    expect(result.stderr).toContain("refusing to remove");
    expect(existsSync(join(work, "notes"))).toBe(true);
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
});

test("stop never signals another process named by a stale PID file", () => {
  const work = mkdtempSync(join(tmpdir(), "ordos-script-"));
  try {
    writeFileSync(join(work, "server.pid"), String(process.pid));
    execFileSync("bash", ["-c", `
      kill() { touch "$ORDOS_INTERFACE_PROJECT/signalled"; }
      source tools/project.sh stop
    `], {
      env: { ...process.env, ORDOS_INTERFACE_PROJECT: work, ORDOS_INTERFACE_BIN: work },
    });
    expect(existsSync(join(work, "signalled"))).toBe(false);
    expect(existsSync(join(work, "server.pid"))).toBe(false);
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
});

test("the development cluster uses the project namespace even after running probes", () => {
  const work = mkdtempSync(join(tmpdir(), "ordos-script-"));
  try {
    mkdirSync(join(work, "tools"));
    writeFileSync(join(work, "tools/kube.sh"), `#!/bin/sh
      echo "$ORDOS_KUBE_NAMESPACE" > "$ORDOS_INTERFACE_PROJECT/namespace"
      echo "$ORDOS_INTERFACE_PROJECT/namespace"
    `, { mode: 0o700 });
    const namespace = execFileSync("bash", ["-c", `
      source tools/project.sh status >/dev/null
      here="$work"
      open_cluster
      cat "$work/kubeconfig.yaml"
    `], {
      encoding: "utf8",
      env: { ...process.env, ORDOS_INTERFACE_PROJECT: work, ORDOS_INTERFACE_BIN: work, ORDOS_KUBE_NAMESPACE: "probes" },
    });
    expect(namespace.trim()).toBe("ordos");
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
});
