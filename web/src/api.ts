import type { ValidationFields } from "./types";

export class ApiError extends Error {
  status: number;
  code: string;
  fields: ValidationFields;

  constructor(status: number, code: string, message: string, fields: ValidationFields = {}) {
    super(message);
    this.status = status;
    this.code = code;
    this.fields = fields;
  }
}

interface ErrorBody {
  error?: { code?: string; message?: string; fields?: ValidationFields };
}

function redirectToLogin() {
  const here = window.location.pathname + window.location.search;
  window.location.assign(`/login?next=${encodeURIComponent(here)}`);
}

async function redirectAfter401() {
  try {
    const res = await fetch("/api/session", { credentials: "same-origin" });
    if (res.ok) {
      const s = (await res.json()) as { setup_required?: boolean };
      if (s.setup_required) {
        window.location.assign("/setup");
        return;
      }
    }
  } catch {
    // fall through to the login page
  }
  redirectToLogin();
}

export async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {
    "X-Requested-With": "solarview",
    Accept: "application/json",
  };
  const init: RequestInit = {
    method,
    credentials: "same-origin",
    headers,
  };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(body);
  }
  const res = await fetch(path, init);
  if (res.status === 204) {
    return undefined as T;
  }
  const text = await res.text();
  let parsed: unknown = undefined;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = undefined;
    }
  }
  if (!res.ok) {
    const b = (parsed as ErrorBody | undefined)?.error;
    const err = new ApiError(
      res.status,
      b?.code ?? "error",
      b?.message ?? `${res.status} ${res.statusText}`,
      b?.fields ?? {},
    );
    if (
      res.status === 401 &&
      path !== "/api/login" &&
      path !== "/api/session" &&
      path !== "/api/setup"
    ) {
      void redirectAfter401();
    }
    throw err;
  }
  return parsed as T;
}

export const api = {
  get: <T>(path: string) => request<T>("GET", path),
  post: <T>(path: string, body?: unknown) => request<T>("POST", path, body),
  put: <T>(path: string, body?: unknown) => request<T>("PUT", path, body),
  del: <T = void>(path: string) => request<T>("DELETE", path),
};
