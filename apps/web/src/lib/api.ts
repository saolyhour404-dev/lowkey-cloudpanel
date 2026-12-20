// Typed fetch wrapper for the L0wkey Cloudpanel API (same-origin /api/v1).

export class ApiError extends Error {
  status: number;
  code: string;
  fields?: Record<string, string>;

  constructor(status: number, code: string, message: string, fields?: Record<string, string>) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.fields = fields;
  }
}

export function getCookie(name: string): string | null {
  if (typeof document === "undefined") return null;
  const match = document.cookie.match(new RegExp(`(?:^|; )${name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}=([^;]*)`));
  return match ? decodeURIComponent(match[1]) : null;
}

export function errorMessage(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.fields && Object.keys(err.fields).length > 0) {
      return Object.values(err.fields).join(" ");
    }
    return err.message;
  }
  if (err instanceof Error) return err.message;
  return "Something went wrong.";
}

interface RequestOptions {
  method?: string;
  body?: unknown;
  formData?: FormData;
  signal?: AbortSignal;
  skipCsrf?: boolean;
}

export async function api<T = unknown>(path: string, options: RequestOptions = {}): Promise<T> {
  const method = options.method ?? (options.body !== undefined || options.formData ? "POST" : "GET");
  const headers: Record<string, string> = { Accept: "application/json" };
  let body: BodyInit | undefined;
  if (options.formData) {
    body = options.formData;
  } else if (options.body !== undefined) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(options.body);
  }
  if (method !== "GET" && method !== "HEAD" && !options.skipCsrf) {
    const csrf = getCookie("lk_csrf");
    if (csrf) headers["X-CSRF-Token"] = csrf;
  }
  let res: Response;
  try {
    res = await fetch(`/api/v1${path}`, { method, headers, body, credentials: "include", signal: options.signal, cache: "no-store" });
  } catch (e) {
    if ((e as Error).name === "AbortError") throw e;
    throw new ApiError(0, "network_error", "Cannot reach the Control Plane API. Check your connection and that the API is running.");
  }
  const contentType = res.headers.get("content-type") ?? "";
  const raw = res.status === 204 ? "" : await res.text();
  let payload: unknown = undefined;
  if (raw) {
    if (contentType.includes("application/json")) {
      try {
        payload = JSON.parse(raw);
      } catch {
        payload = undefined;
      }
    } else {
      payload = raw;
    }
  }
  if (!res.ok) {
    const errBody = (payload as { error?: { code?: string; message?: string; fields?: Record<string, string> } } | undefined)?.error;
    if (res.status === 401 && typeof window !== "undefined" && !path.startsWith("/auth/") && !path.startsWith("/agent/")) {
      window.dispatchEvent(new CustomEvent("lk:unauthorized"));
    }
    throw new ApiError(res.status, errBody?.code ?? `http_${res.status}`, errBody?.message ?? `Request failed with HTTP ${res.status}`, errBody?.fields);
  }
  return payload as T;
}

export const apiGet = <T>(path: string, signal?: AbortSignal) => api<T>(path, { method: "GET", signal });
export const apiPost = <T>(path: string, body?: unknown) => api<T>(path, { method: "POST", body });
export const apiPut = <T>(path: string, body?: unknown) => api<T>(path, { method: "PUT", body });
export const apiPatch = <T>(path: string, body?: unknown) => api<T>(path, { method: "PATCH", body });
export const apiDelete = <T>(path: string) => api<T>(path, { method: "DELETE" });
export const apiUpload = <T>(path: string, formData: FormData) => api<T>(path, { method: "POST", formData });

/** Build a query string from a record, skipping empty values. */
export function qs(params: Record<string, string | number | boolean | undefined | null>): string {
  const sp = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== "") sp.set(k, String(v));
  }
  const s = sp.toString();
  return s ? `?${s}` : "";
}

/** WebSocket URL for a given API path (e.g. "/ws/logs?..."). */
export function wsUrl(path: string): string {
  const explicit = process.env.NEXT_PUBLIC_WS_BASE;
  if (explicit) return `${explicit.replace(/\/$/, "")}${path}`;
  if (typeof window === "undefined") return path;
  const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
  return `${proto}//${window.location.host}/api/v1${path}`;
}

/** Absolute API origin for non-JSON downloads that need real navigation (e.g. logs export). */
export function apiDownloadUrl(path: string): string {
  return `/api/v1${path}`;
}
