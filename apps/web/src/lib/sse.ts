import { useEffect, useRef, useState } from "react";
import type { Frame } from "@/lib/ws";

export type StreamStatus = "connecting" | "open" | "closed";
export type StreamRole = "controller" | "viewer";

export interface SessionStream {
  frames: Frame[];
  status: StreamStatus;
  role: StreamRole;
}

/**
 * Live session stream over SSE: GET /api/sessions/{id}/stream. EventSource reconnects
 * natively with Last-Event-ID, so no frame is missed; we still dedupe by seq because the
 * resume boundary can re-deliver one event. Control is separate POSTs (see queries.ts).
 */
export function useSessionStream(sessionId: string | null): SessionStream {
  const [frames, setFrames] = useState<Frame[]>([]);
  const [status, setStatus] = useState<StreamStatus>("connecting");
  const [role, setRole] = useState<StreamRole>("viewer");
  const seenSeq = useRef<Set<number>>(new Set());

  useEffect(() => {
    if (!sessionId) {
      setFrames([]);
      setStatus("closed");
      return;
    }
    setFrames([]);
    seenSeq.current = new Set();
    setStatus("connecting");

    let url = `/api/sessions/${sessionId}/stream?last_seq=0`;
    // Clerk mode: EventSource can't set headers, so pass the token in the query (backend
    // accepts ?token= like the WS path). Best-effort sync read; AUTH_DISABLED needs nothing.
    // ponytail/security: a bearer token in the URL can leak via logs/referrer. Inert in dev
    // (AUTH_DISABLED = no token) and mirrors the existing ws.ts path. BEFORE enabling Clerk
    // auth, switch to @microsoft/fetch-event-source (Authorization header) or a one-time
    // server-issued SSE ticket so no bearer travels in the URL.
    const token = (window as any).Clerk?.session?.lastToken;
    if (token) url += "&token=" + encodeURIComponent(token);

    const es = new EventSource(url, { withCredentials: true });
    es.onopen = () => setStatus("open");
    es.addEventListener("control", (e) => {
      try {
        const r = JSON.parse((e as MessageEvent).data)?.role;
        if (r) setRole(r as StreamRole);
      } catch { /* ignore */ }
    });
    es.onmessage = (e) => {
      try {
        const f = JSON.parse(e.data) as Frame;
        if (seenSeq.current.has(f.seq)) return; // resume-boundary dup
        seenSeq.current.add(f.seq);
        setFrames((prev) => [...prev, f]);
      } catch { /* ignore malformed */ }
    };
    es.onerror = () => setStatus("connecting"); // EventSource auto-reconnects; just reflect it

    return () => es.close();
  }, [sessionId]);

  return { frames, status, role };
}
