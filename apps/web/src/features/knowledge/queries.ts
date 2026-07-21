// Knowledge domain data layer — KBs, their wiki markdown files, link-graph, and vector search.
// react-query hooks over the shared `api` client. Mirrors the agents CRUD pattern.
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { queryClient, queryKeys } from "@/lib/query";

// --- shapes bound to the Go store JSON ---
export interface KB {
  id: string;
  org_id: string;
  name: string;
  chunks: number;
  managed_by: "user" | "ai";
}
export interface KFile {
  path: string;
  title: string;
}
export interface KBGraphNode {
  id: string; // file path
  label: string; // basename
  links: number; // degree
}
export interface KBGraphEdge {
  source: string;
  target: string;
}
export interface KBGraph {
  nodes: KBGraphNode[];
  edges: KBGraphEdge[];
}
// KHit mirrors store.KHit — a search result chunk.
export interface KHit {
  kb_id: string;
  doc_id: string;
  path: string;
  heading: string;
  content: string;
  distance: number;
}

const kbFilesKey = (id: string) => ["kb", id, "files"] as const;
const kbFileKey = (id: string, path: string) => ["kb", id, "file", path] as const;
const kbGraphKey = (id: string) => ["kb", id, "graph"] as const;

// --- KB list / create ---
export function useKBs() {
  return useQuery({ queryKey: queryKeys.kb, queryFn: () => api.get<KB[]>("/kb") });
}

export function useCreateKB() {
  return useMutation({
    mutationFn: (name: string) => api.post<{ id: string }>("/kb", { name }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.kb });
      toast.success("Knowledge base created");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to create KB"),
  });
}

export function useDeleteKB() {
  return useMutation({
    mutationFn: (id: string) => api.del<void>(`/kb/${id}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.kb });
      toast.success("Knowledge base deleted");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to delete KB"),
  });
}

// --- files ---
export function useKBFiles(kbId: string) {
  return useQuery({
    queryKey: kbFilesKey(kbId),
    queryFn: () => api.get<KFile[]>(`/kb/${kbId}/files`),
    enabled: !!kbId,
  });
}

export function useKBFile(kbId: string, path?: string) {
  return useQuery({
    queryKey: kbFileKey(kbId, path ?? ""),
    queryFn: () => api.get<{ content: string }>(`/kb/${kbId}/file?path=${encodeURIComponent(path!)}`),
    enabled: !!kbId && !!path,
  });
}

function invalidateKB(kbId: string) {
  queryClient.invalidateQueries({ queryKey: kbFilesKey(kbId) });
  queryClient.invalidateQueries({ queryKey: kbGraphKey(kbId) });
  queryClient.invalidateQueries({ queryKey: queryKeys.kb }); // chunk counts change
}

export function useUpsertFile(kbId: string) {
  return useMutation({
    mutationFn: (b: { path: string; content: string }) =>
      api.post<{ path: string; chunks: number }>(`/kb/${kbId}/files`, b),
    onSuccess: (_d, b) => {
      invalidateKB(kbId);
      queryClient.invalidateQueries({ queryKey: kbFileKey(kbId, b.path) });
      toast.success("Saved");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to save file"),
  });
}

export function useDeleteFile(kbId: string) {
  return useMutation({
    mutationFn: (path: string) => api.del<void>(`/kb/${kbId}/file?path=${encodeURIComponent(path)}`),
    onSuccess: () => {
      invalidateKB(kbId);
      toast.success("File deleted");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to delete file"),
  });
}

export function useKBGraph(kbId: string) {
  return useQuery({
    queryKey: kbGraphKey(kbId),
    queryFn: () => api.get<KBGraph>(`/kb/${kbId}/graph`),
    enabled: !!kbId,
  });
}

// Search is a mutation (POST body). Requires an embedder server-side; may 503 in keyless dev.
export function useKBSearch() {
  return useMutation({
    mutationFn: (b: { query: string; kb_ids?: string[]; k?: number }) =>
      api.post<KHit[]>("/kb/search", b),
    onError: (e: Error) => toast.error(e.message || "Search unavailable"),
  });
}

// Multipart upload — the JSON api client can't send FormData, so mirror its auth headers here.
export function useUpload(kbId: string) {
  return useMutation({
    mutationFn: async (files: FileList) => {
      const fd = new FormData();
      Array.from(files).forEach((f) => fd.append("file", f, f.name));
      const headers: Record<string, string> = {};
      const session = window.Clerk?.session;
      if (session) {
        const t = await session.getToken();
        if (t) headers.Authorization = "Bearer " + t;
      }
      const ws = localStorage.getItem("aap_ws");
      if (ws) headers["X-Workspace-Id"] = ws;
      const res = await fetch(`/api/kb/${kbId}/upload`, {
        method: "POST",
        credentials: "same-origin",
        headers,
        body: fd,
      });
      if (!res.ok) throw new Error((await res.text().catch(() => "")) || res.statusText);
      return res.json() as Promise<{ files: number }>;
    },
    onSuccess: (d) => {
      invalidateKB(kbId);
      toast.success(`Uploaded ${d.files} file${d.files === 1 ? "" : "s"}`);
    },
    onError: (e: Error) => toast.error(e.message || "Upload failed"),
  });
}
