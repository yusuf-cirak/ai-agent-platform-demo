// Control channel for the SSE chat screen: acquire/release/intervene over POST
// /api/sessions/{id}/control (SSE itself is one-way). Mirrors the old WS `send`.
import { useMutation } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/lib/api";

interface ControlBody {
  action: "acquire" | "release" | "intervene";
  cmd?: string;
  payload?: unknown;
}
/** An image or PDF sent with a chat message (base64, validated server-side). */
export interface Attachment {
  name: string;
  mime: string;
  data: string;
}

export const ATTACHMENT_TYPES = ["image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf"];
export const ATTACHMENT_MAX_FILES = 4;
export const ATTACHMENT_MAX_BYTES = 5 * 1024 * 1024; // all files of one message together

interface ControlResult {
  ok: boolean;
  role?: "controller" | "viewer";
  error?: string;
}

export function useControl(sessionId: string) {
  return useMutation({
    mutationFn: (body: ControlBody) =>
      api.post<ControlResult>(`/sessions/${sessionId}/control`, body),
    onError: (e: Error) => toast.error(e.message || "Control failed"),
  });
}

// Convenience wrappers built on one control mutation. `onRole` (optional) fires with the
// server's role after acquire/release so the caller can flip its controller UI immediately —
// the SSE stream only sends role once at connect, so it wouldn't reflect a fresh acquire.
export function useSessionControls(
  sessionId: string,
  onRole?: (role: "controller" | "viewer") => void,
) {
  const ctrl = useControl(sessionId);
  return {
    acquire: () =>
      ctrl.mutate({ action: "acquire" }, { onSuccess: (r) => r.ok && onRole?.(r.role ?? "controller") }),
    release: () => ctrl.mutate({ action: "release" }, { onSuccess: () => onRole?.("viewer") }),
    cmd: (cmd: "pause" | "resume" | "cancel") => ctrl.mutate({ action: "intervene", cmd }),
    inject: (message: string, attachments: Attachment[] = []) =>
      ctrl.mutate({
        action: "intervene",
        cmd: "inject_message",
        payload: attachments.length ? { message, attachments } : { message },
      }),
    approve: (request_id: number) =>
      ctrl.mutate({ action: "intervene", cmd: "approve_tool", payload: { request_id } }),
    reject: (request_id: number) =>
      ctrl.mutate({
        action: "intervene",
        cmd: "reject_tool",
        payload: { request_id, mode: "feedback", feedback: "Rejected by operator." },
      }),
    answer: (request_id: number, selected: string[], comment: string) =>
      ctrl.mutate({ action: "intervene", cmd: "answer", payload: { request_id, selected, comment } }),
    pending: ctrl.isPending,
  };
}
