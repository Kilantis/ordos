import { apiUrl, get, mutate } from "./http";
import type {
  ConfigurationChange,
  ConfigurationMissing,
  ConfigurationSync,
  ConfigurationSyncResult,
} from "./contract";
export type {
  ConfigurationChange,
  ConfigurationMissing,
  ConfigurationSync,
  ConfigurationSyncResult,
};

// The subjects of the configuration files, each with its own page.
export type ConfigurationSubject =
  | "parameters"
  | "secrets"
  | "registries"
  | "prices"
  | "execution"
  | "indexing"
  | "lifecycle"
  | "audit";

// The configuration files of the given subjects, by file name.
export function configurationFiles(subjects: ConfigurationSubject[]) {
  return get<{ files: Record<string, string> }>("/configuration/files", {
    query: { subject: subjects },
  });
}

export function syncConfiguration(body: ConfigurationSync) {
  return mutate<ConfigurationSyncResult>("POST", "/configuration:sync", {
    body,
  });
}

// Address of the ZIP archive of every configuration file.
export function configurationExportUrl(): string {
  return apiUrl("/configuration:export");
}
