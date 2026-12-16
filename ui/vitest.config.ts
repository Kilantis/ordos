import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

export default defineConfig({
  resolve: { dedupe: ["react", "react-dom"] },
  plugins: [react()],
  test: {
    // Exercise time-zone conversion with a non-integer UTC offset.
    env: { TZ: "Asia/Kolkata" },
    // Keep test timeouts longer than the page assertion timeout.
    testTimeout: 20000,
    coverage: {
      provider: "v8",
      include: ["src/**"],
      exclude: [
        "src/**/*.test.ts",
        "src/**/*.test.tsx",
        "src/testing/**",
        "src/main.tsx",
      ],
      reporter: ["text"],
    },
    projects: [
      {
        extends: true,
        test: {
          name: "unit",
          setupFiles: ["src/testing/dom.ts"],
          maxWorkers: 4,
          environment: "jsdom",
          include: ["src/**/*.test.ts", "src/**/*.test.tsx"],
          // Explicit exclusions replace Vitest defaults.
          exclude: [
            "**/node_modules/**",
            "**/dist/**",
            "src/**/*.integration.test.ts",
            "src/**/*.integration.test.tsx",
            "src/**/*.browser.test.ts",
          ],
        },
      },
      {
        extends: true,
        test: {
          name: "browser",
          // Chromium takes its default language from the system locale; the
          // tests read the English interface unless they choose a language.
          env: {
            TZ: "Asia/Kolkata",
            LANG: "en_US.UTF-8",
            LANGUAGE: "en",
            LC_ALL: "en_US.UTF-8",
          },
          fileParallelism: false,
          environment: "node",
          include: ["src/**/*.browser.test.ts"],
          globalSetup: ["tools/served.ts"],
        },
      },
      {
        extends: true,
        test: {
          name: "integration",
          fileParallelism: false,
          environment: "jsdom",
          include: [
            "src/**/*.integration.test.ts",
            "src/**/*.integration.test.tsx",
          ],
          globalSetup: ["tools/live.ts"],
          setupFiles: ["src/testing/dom.ts", "src/testing/live.ts"],
        },
      },
    ],
  },
});
