// Requests to the server and what all areas share.

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    /** Machine-readable reason, e.g. `already_in_library`; only some endpoints send one. */
    public code?: string,
    /** The rest of the error body, e.g. the quota. */
    public data?: Record<string, unknown>,
  ) {
    super(message);
  }
}

// Called when the server says the session is gone, so the app can show the login.
let onUnauthorized: () => void = () => {};

export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn;
}

export async function request<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  // Uploads go as they are: a form sets its Content-Type with the boundary, a file (Blob) has its type.
  const raw = body instanceof FormData || body instanceof Blob;
  const res = await fetch(path, {
    method,
    signal,
    headers: { Accept: "application/json", ...(body !== undefined && !raw ? { "Content-Type": "application/json" } : {}) },
    body: body === undefined || raw ? (body as FormData | Blob | undefined) : JSON.stringify(body),
  });
  if (!res.ok) {
    let message = `${res.status} ${path}`;
    let data: Record<string, unknown> | undefined;
    try {
      data = await res.json();
      message = (data?.error as string | undefined) ?? message;
    } catch {
      /* not JSON */
    }
    if (res.status === 401 && !path.startsWith("/api/auth/")) onUnauthorized();
    throw new ApiError(res.status, message, data?.code as string | undefined, data);
  }
  if (res.status === 204 || res.headers.get("Content-Length") === "0") return undefined as T;
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

export const get = <T>(path: string, signal?: AbortSignal) => request<T>("GET", path, undefined, signal);

export function qs(params: Record<string, string | number | undefined>): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== "") p.set(k, String(v));
  const s = p.toString();
  return s ? `?${s}` : "";
}

export interface Page<T> {
  items: T[];
  next?: string;
}

/** A page of a list of the wishes page; `total` counts the whole (filtered) list. */
export interface PagedList<T> extends Page<T> {
  total: number;
}
