// Use absolute asset paths so nested application routes load the same bundle.
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { fileURLToPath } from "node:url";
import { readFileSync } from "node:fs";
import { execFileSync } from "node:child_process";

declare const process: { env: Record<string, string | undefined> };

const server =
  process.env.ORDOS_SERVER ?? installed() ?? "http://172.17.0.1:18099";

// Vite and ordosd use different origins during development. Authentication checks
// Origin against api-url, so this local proxy supplies the configured origin.
// Production serves both from ordosd and must preserve the browser's Origin.
const origin = process.env.ORDOS_ORIGIN ?? installed() ?? server;

function buildVersion(): string {
  if (process.env.ORDOS_VERSION) return process.env.ORDOS_VERSION;
  try {
    const options = {
      cwd: new URL("..", import.meta.url),
      encoding: "utf8" as const,
    };
    const revision = execFileSync(
      "git",
      ["rev-parse", "--short", "HEAD"],
      options,
    ).trim();
    const dirty = execFileSync(
      "git",
      ["status", "--porcelain"],
      options,
    ).trim();
    return revision + (dirty ? "-dirty" : "");
  } catch {
    return "dev";
  }
}

function installed(): string | undefined {
  try {
    const config = readFileSync(
      new URL("../tmp/interface-project/config.yaml", import.meta.url),
      "utf8",
    );
    return /^api-url:\s*(\S+)/m.exec(config)?.[1];
  } catch {
    return undefined;
  }
}

export default defineConfig({
  resolve: { dedupe: ["react", "react-dom"] },
  base: "/",
  define: {
    "import.meta.env.VITE_BUILD_VERSION": JSON.stringify(buildVersion()),
  },
  plugins: [react()],
  server: {
    fs: {
      allow: [
        fileURLToPath(new URL(".", import.meta.url)),
        fileURLToPath(new URL("../design-system/src", import.meta.url)),
      ],
    },
    proxy: {
      "/.well-known": { target: server, changeOrigin: false },
      "/api": {
        target: server,
        changeOrigin: false,
        headers: { Origin: origin },
      },
      "/hooks": {
        target: server,
        changeOrigin: false,
        headers: { Origin: origin },
      },
    },
  },
  build: {
    outDir: "../build/ordos/dist",
    emptyOutDir: true,
    assetsDir: "assets",
    assetsInlineLimit: 0,
    sourcemap: false,
  },
});
