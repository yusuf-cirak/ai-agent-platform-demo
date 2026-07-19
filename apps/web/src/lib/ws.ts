import { useEffect, useRef, useState } from "react";

export interface Frame {
  seq: number;
  type: string;
  payload: any;
  ts: string;
}
export type WatchStatus = "connecting" | "open" | "closed";
export type WatchRole = "controller" | "viewer";

export interface SessionWatch {
  frames: Frame[];
  status: WatchStatus;
  role: WatchRole;
  send: (action: string, cmd?: string, payload?: unknown) => void;
}

/** Live session stream over WS: /api/sessions/{id}/watch. Same-origin; appends Clerk token when present. */
export function useSessionWatch(sessionId: string | null): SessionWatch {
  const [frames, setFrames] = useState<Frame[]>([]);
  const [status, setStatus] = useState<WatchStatus>("connecting");
  const [role, setRole] = useState<WatchRole>("viewer");
  const wsRef = useRef<WebSocket | null>(null);

  useEffect(() => {
    if (!sessionId) {
      setFrames([]);
      setStatus("closed");
      return;
    }
    let alive = true;
    let retried = false;

    const open = async () => {
      const proto = location.protocol === "https:" ? "wss" : "ws";
      let url = `${proto}://${location.host}/api/sessions/${sessionId}/watch?last_seq=0`;
      const session = window.Clerk?.session;
      if (session) {
        const t = await session.getToken();
        if (t) url += "&token=" + encodeURIComponent(t);
      }
      if (!alive) return;

      const sock = new WebSocket(url);
      wsRef.current = sock;
      setStatus("connecting");

      sock.onopen = () => alive && setStatus("open");
      sock.onmessage = (e) => {
        if (!alive) return;
        try {
          const f = JSON.parse(e.data) as Frame;
          if (f.type === "control") {
            // hub sends control frames with `role` at the top level
            // ({type:"control", role}); older shape nested it under payload.
            const r = (f as any).role ?? f.payload?.role;
            if (r) setRole(r as WatchRole);
            return;
          }
          setFrames((prev) => [...prev, f]);
        } catch {
          /* ignore malformed frame */
        }
      };
      sock.onclose = () => {
        if (!alive) return;
        setStatus("closed");
        if (!retried) {
          retried = true;
          setTimeout(() => alive && open(), 1000);
        }
      };
      sock.onerror = () => sock.close();
    };

    setFrames([]);
    open();
    return () => {
      alive = false;
      wsRef.current?.close();
      wsRef.current = null;
    };
  }, [sessionId]);

  const send = (action: string, cmd?: string, payload?: unknown) => {
    const sock = wsRef.current;
    if (sock?.readyState === WebSocket.OPEN) {
      sock.send(JSON.stringify({ action, cmd, payload }));
    }
  };

  return { frames, status, role, send };
}
