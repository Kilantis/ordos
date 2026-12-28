import { get } from "./http";
import type { AuditPageOfRecord, AuditRecord } from "./contract";
export type { AuditRecord } from "./contract";

export type AuditClass = AuditRecord["class"];

export interface AuditFilters {
  class?: AuditClass;
  principal?: string;
  operation?: string;
  run?: string;
  jobRun?: string;
  text?: string;
  /** Inclusive and exclusive RFC3339 timestamps. */
  from?: string;
  to?: string;
}

// The recorded requests, newest first.
export function auditRecords(
  filters: AuditFilters,
  page: { cursor?: string; limit: number },
) {
  return get<AuditPageOfRecord>("/audit", {
    query: { ...filters, pageSize: page.limit, pageToken: page.cursor },
  });
}
