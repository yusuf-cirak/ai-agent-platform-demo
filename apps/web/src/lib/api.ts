// Thin, same-origin fetch wrapper. Vite proxies /api → control plane (:8080).
// Auth: Clerk JWT when signed in; X-Workspace-Id from localStorage when set.
// In AUTH_DISABLED dev (no Clerk), both headers are absent and the api bypass handles it.
declare global {
  interface Window {
    Clerk?: any;
  }
}

export class ApiError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

async function req<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {};
  if (body !== undefined) headers["Content-Type"] = "application/json";

  const session = window.Clerk?.session;
  if (session) {
    const t = await session.getToken();
    if (t) headers.Authorization = "Bearer " + t;
  }
  const ws = localStorage.getItem("aap_ws");
  if (ws) headers["X-Workspace-Id"] = ws;

  // Product routes are namespaced under /api (control plane reserves /api/control-plane/*).
  const res = await fetch("/api" + path, {
    method,
    credentials: "same-origin",
    headers: Object.keys(headers).length ? headers : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  if (!res.ok) {
    const text = await res.text().catch(() => res.statusText);
    throw new ApiError(res.status, text || res.statusText);
  }
  if (res.status === 204) return undefined as T;
  const ct = res.headers.get("content-type") || "";
  return (ct.includes("application/json") ? res.json() : res.text()) as Promise<T>;
}

export const api = {
  get: <T>(p: string) => req<T>("GET", p),
  post: <T>(p: string, body?: unknown) => req<T>("POST", p, body),
  put: <T>(p: string, body?: unknown) => req<T>("PUT", p, body),
  del: <T>(p: string) => req<T>("DELETE", p),
};
