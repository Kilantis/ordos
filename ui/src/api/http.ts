// Same-origin API requests use the session cookie and an in-memory CSRF token.
export interface ApiError {
  code: string;
  message: string;
  args?: Record<string, string>;
  details?: {
    type: string;
    violations?: FieldViolation[];
    retryAfterSeconds?: number;
  }[];
}

export interface FieldViolation {
  field: string;
  code?: string;
  description: string;
}

export type ApiResult<T> =
  | { ok: true; value: T; etag?: string }
  | { ok: false; error: ApiError };

const root = "/api/v1";

let csrf = "";

export function setCsrfToken(token: string | undefined): void {
  csrf = token ?? "";
}

export function clearCsrfToken(): void {
  csrf = "";
}

const signInPath = "/sign-in";
let logoutPending = false;

// Only the logout response knows whether the browser must visit Identity.
// Ignore concurrent 403 redirects until navigation or a failed logout.
export function setLogoutPending(pending: boolean): void {
  logoutPending = pending;
}

// Only failed reads redirect: a mutation can also fail its origin check.
function redirectToSignIn(): void {
  if (
    logoutPending ||
    typeof window === "undefined" ||
    window.location.pathname === signInPath
  ) {
    return;
  }
  csrf = "";
  const next = window.location.pathname === "/cli-login"
    ? "?next=" + encodeURIComponent(window.location.pathname + window.location.search)
    : "";
  window.location.assign(signInPath + next);
}

export function getCsrfToken(): string {
  return csrf;
}

interface RequestOptions {
  etag?: string;
  query?: Record<string, string | number | boolean | string[] | undefined>;
  body?: unknown;
  rawBody?: Blob;
  createOnly?: boolean;
  responseFormat?: "json" | "text" | "bytes" | "none" | "location";
  signal?: AbortSignal;
}

export function get<T>(
  path: string,
  options: RequestOptions = {},
): Promise<ApiResult<T>> {
  return send<T>("GET", path, options);
}

export function mutate<T>(
  method: "POST" | "PUT" | "PATCH" | "DELETE",
  path: string,
  options: RequestOptions = {},
): Promise<ApiResult<T>> {
  return send<T>(method, path, options);
}

export function apiUrl(path: string, query?: RequestOptions["query"]): string {
  const search = new URLSearchParams();
  for (const [name, value] of Object.entries(query ?? {})) {
    if (value === undefined) continue;
    if (Array.isArray(value)) {
      for (const one of value) search.append(name, one);
      continue;
    }
    search.append(name, String(value));
  }
  const data = search.toString();
  return root + path + (data === "" ? "" : "?" + data);
}

async function send<T>(
  method: string,
  path: string,
  options: RequestOptions,
): Promise<ApiResult<T>> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (options.body !== undefined) headers["Content-Type"] = "application/json";
  if (options.rawBody !== undefined)
    headers["Content-Type"] = "application/octet-stream";
  if (options.createOnly) headers["If-None-Match"] = "*";
  if (options.etag !== undefined) headers["If-Match"] = options.etag;
  if (method !== "GET" && csrf !== "") headers["X-CSRF-Token"] = csrf;

  let response: Response;
  try {
    response = await fetch(apiUrl(path, options.query), {
      method,
      headers,
      credentials: "include",
      body:
        options.rawBody ??
        (options.body === undefined ? undefined : JSON.stringify(options.body)),
      signal: options.signal,
    });
  } catch (thrown) {
    return { ok: false, error: requestError(thrown) };
  }

  if (!response.ok) {
    const error = await readError(response);
    if (method === "GET" && error.code === "FORBIDDEN") redirectToSignIn();
    return { ok: false, error };
  }

  return readResponse<T>(response, options.responseFormat);
}

async function readResponse<T>(
  response: Response,
  format?: RequestOptions["responseFormat"],
): Promise<ApiResult<T>> {
  if (!response.ok) return { ok: false, error: await readError(response) };
  if (format === "location")
    return { ok: true, value: response.headers.get("Location") as T };
  if (format === "none" || response.status === 204)
    return { ok: true, value: undefined as T };
  try {
    const value =
      format === "bytes"
        ? new Uint8Array(await response.arrayBuffer())
        : format === "text"
          ? await response.text()
          : await response.json();
    return { ok: true, value: value as T, etag: response.headers.get("ETag") ?? undefined };
  } catch {
    return {
      ok: false,
      error: { code: "INTERNAL", message: "Unable to read the API response" },
    };
  }
}

async function readError(response: Response): Promise<ApiError> {
  let data: unknown;
  try {
    data = await response.json();
  } catch {
    data = undefined;
  }
  const failure = data as
    | {
        errorCode?: string;
        message?: string;
        args?: Record<string, string>;
        details?: ApiError["details"];
      }
    | undefined;
  if (failure?.errorCode !== undefined) {
    return {
      code: failure.errorCode,
      message: failure.message ?? "",
      args: failure.args,
      details: failure.details,
    };
  }
  return {
    code: errorCodeForStatus(response.status),
    message: failure?.message ?? response.statusText,
  };
}

function errorCodeForStatus(status: number): string {
  switch (status) {
    case 400:
      return "INVALID_ARGUMENT";
    case 401:
    case 403:
      return "FORBIDDEN";
    case 404:
      return "NOT_FOUND";
    case 405:
      return "METHOD_NOT_ALLOWED";
    case 409:
    case 412:
      return "CONFLICT";
    case 429:
      return "RATE_LIMITED";
    default:
      return "INTERNAL";
  }
}

function requestError(thrown: unknown): ApiError {
  if (thrown instanceof DOMException && thrown.name === "AbortError") {
    return { code: "CANCELLED", message: "the request was abandoned" };
  }
  return { code: "UNREACHABLE", message: "ordos did not answer" };
}
