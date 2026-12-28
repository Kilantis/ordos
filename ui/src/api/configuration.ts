import { apiUrl, get, mutate } from "./http";
import type {
  ConfigurationApply,
  ConfigurationChange,
  ConfigurationMissing,
  ConfigurationResult,
} from "./contract";
export type {
  ConfigurationApply,
  ConfigurationChange,
  ConfigurationMissing,
  ConfigurationResult,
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

export function applyConfiguration(body: ConfigurationApply) {
  return mutate<ConfigurationResult>("POST", "/configuration:apply", {
    body,
  });
}

// Address of the ZIP archive of every configuration file.
export function configurationExportUrl(): string {
  return apiUrl("/configuration:export");
}
