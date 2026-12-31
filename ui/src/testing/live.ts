// Add the API origin and a cookie jar to requests from jsdom integration tests.
import { afterAll, beforeAll } from "vitest";
import { FormData as NodeFormData, fetch as nodeFetch } from "undici";
import { Blob as NodeBlob, File as NodeFile } from "node:buffer";
import { clearCsrfToken, setCsrfToken } from "../api/http";
import type { Definitions } from "../api/api";

const project = process.env.ORDOS_INTERFACE_ADDRESS ?? "http://127.0.0.1:18099";

const origin = process.env.ORDOS_INTERFACE_ORIGIN ?? project;

export const address = project;

export async function findRunId(type: string, id: string): Promise<string> {
  const { runs } = await import("../api/api");
  const answer = await runs({ element: { type, id } });
  if (!answer.ok || answer.value.length === 0) {
    throw new Error(`ordos holds no run of ${type}/${id}`);
  }
  return answer.value[0].id;
}

// Return attempts in chronological attempt order.
export async function findAttemptIds(
  run: string,
  job: string,
): Promise<string[]> {
  const { attempts } = await import("../api/api");
  const answer = await attempts(run);
  if (!answer.ok) {
    throw new Error(`ordos would not answer the attempts of ${run}`);
  }
  return answer.value
    .filter((attempt) => attempt.job === job)
    .sort((first, second) => first.number - second.number)
    .map((attempt) => attempt.id);
}

// Publish the current definitions changed by edit. The returned function
// publishes the previous workflows and triggers again.
export async function publishChanged(
  edit: (definitions: Definitions) => void,
): Promise<() => Promise<void>> {
  const { definitions, publishDraft, saveDraft } = await import("../api/api");
  const { openDraft } = await import("./drafts");
  const before = await definitions();
  if (!before.ok) throw new Error(before.error.message);
  const publish = async (change: (definitions: Definitions) => void) => {
    const opened = await openDraft();
    if (!opened.ok) throw new Error(opened.error.message);
    const content = structuredClone(opened.value.definitions);
    change(content);
    const saved = await saveDraft(opened.value.id, content, opened.value.etag);
    if (!saved.ok) throw new Error(saved.error.message);
    const done = await publishDraft(saved.value);
    if (!done.ok) throw new Error(done.error.message);
  };
  await publish(edit);
  return () =>
    publish((content) => {
      content.workflows = structuredClone(before.value.workflows);
      content.triggers = structuredClone(before.value.triggers);
    });
}

export const operator = process.env.ORDOS_INTERFACE_OPERATOR ?? "operator";
export const password =
  process.env.ORDOS_INTERFACE_PASSWORD ?? "interface-development-password";

const jar = new Map<string, string>();

function cookieHeader(): string {
  return [...jar].map(([name, value]) => `${name}=${value}`).join("; ");
}

function storeResponseCookies(answer: Response): void {
  // The jar is scoped to one test origin.
  for (const set of answer.headers.getSetCookie()) {
    const [pair] = set.split(";");
    const cut = pair.indexOf("=");
    if (cut < 0) continue;
    const name = pair.slice(0, cut).trim();
    const value = pair.slice(cut + 1).trim();
    if (value === "" || /expires=thu, 01 jan 1970/i.test(set)) jar.delete(name);
    else jar.set(name, value);
  }
}

export function clearCookies(): void {
  jar.clear();
}

const originalFetch = globalThis.fetch;
const browserFormData = globalThis.FormData;
const browserBlob = globalThis.Blob;
const browserFile = globalThis.File;

// Reuse the suite session to avoid triggering the login rate limit.
beforeAll(() => {
  // Node fetch needs its own multipart and Blob implementations, not jsdom objects.
  globalThis.FormData = NodeFormData as unknown as typeof FormData;
  globalThis.Blob = NodeBlob as unknown as typeof Blob;
  globalThis.File = NodeFile as unknown as typeof File;
  jar.clear();
  clearCsrfToken();
  globalThis.fetch = async (
    input: RequestInfo | URL,
    options?: RequestInit,
  ): Promise<Response> => {
    const requestedUrl =
      typeof input === "string"
        ? input
        : input instanceof URL
          ? input.href
          : input.url;
    const url = requestedUrl.startsWith("/")
      ? project + requestedUrl
      : requestedUrl;
    if (new URL(url).origin !== new URL(project).origin)
      return nodeFetch(
        url,
        options as Parameters<typeof nodeFetch>[1],
      ) as unknown as Promise<Response>;
    const headers = new Headers(options?.headers);
    headers.set("Origin", origin);
    const cookie = cookieHeader();
    if (cookie !== "") headers.set("Cookie", cookie);
    const answer = await nodeFetch(url, {
      ...options,
      headers: Object.fromEntries(headers),
      credentials: undefined,
    } as Parameters<typeof nodeFetch>[1]);
    storeResponseCookies(answer as unknown as Response);
    return answer as unknown as Response;
  };

  const session = process.env.ORDOS_INTERFACE_SESSION;
  if (session !== undefined && session.includes("=")) {
    jar.set(
      session.slice(0, session.indexOf("=")),
      session.slice(session.indexOf("=") + 1),
    );
  }
  setCsrfToken(process.env.ORDOS_INTERFACE_CSRF);
});

afterAll(() => {
  globalThis.fetch = originalFetch;
  globalThis.FormData = browserFormData;
  globalThis.Blob = browserBlob;
  globalThis.File = browserFile;
  jar.clear();
  clearCsrfToken();
});
