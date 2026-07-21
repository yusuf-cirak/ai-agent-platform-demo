// Skills domain data layer — a skill is a named prompt fragment (optionally with files) bound to agents.
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { queryClient, queryKeys } from "@/lib/query";

export interface Skill {
  id: string;
  org_id: string;
  name: string;
  prompt: string;
  is_system: boolean;
  files?: Record<string, string>;
  slug?: string;
  origin?: string; // custom | catalog | import
}

export interface SkillBody {
  name: string;
  prompt: string;
}

export interface SkillCatalogEntry {
  slug: string;
  name: string;
  category: string;
  description: string;
  prompt_preview: string;
  file_count: number;
}

export function useSkills() {
  return useQuery({
    queryKey: queryKeys.skills,
    queryFn: () => api.get<Skill[]>("/skills"),
  });
}

export function useSkillCatalog() {
  return useQuery({
    queryKey: [...queryKeys.skills, "catalog"] as const,
    queryFn: () => api.get<SkillCatalogEntry[]>("/skills/catalog"),
  });
}

function invalidateSkills() {
  queryClient.invalidateQueries({ queryKey: queryKeys.skills });
}

export function useCreateSkill() {
  return useMutation({
    mutationFn: (body: SkillBody) => api.post<{ id: string }>("/skills", body),
    onSuccess: () => {
      invalidateSkills();
      toast.success("Skill created");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to create skill"),
  });
}

export function useAddFromCatalog() {
  return useMutation({
    mutationFn: (catalog_key: string) => api.post<{ id: string }>("/skills", { catalog_key }),
    onSuccess: () => {
      invalidateSkills();
      toast.success("Skill added");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to add skill"),
  });
}

type ImportBody = { source: "paste"; content: string } | { source: "github"; url: string };

export function useImportSkill() {
  return useMutation({
    mutationFn: (body: ImportBody) => api.post<{ id: string }>("/skills/import", body),
    onSuccess: () => {
      invalidateSkills();
      toast.success("Skill imported");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to import skill"),
  });
}

// Multipart upload — the JSON api client can't send FormData, so mirror its auth headers here.
export function useUploadSkill() {
  return useMutation({
    mutationFn: async (file: File) => {
      const fd = new FormData();
      fd.append("file", file, file.name);
      const headers: Record<string, string> = {};
      const session = window.Clerk?.session;
      if (session) {
        const t = await session.getToken();
        if (t) headers.Authorization = "Bearer " + t;
      }
      const ws = localStorage.getItem("aap_ws");
      if (ws) headers["X-Workspace-Id"] = ws;
      const res = await fetch("/api/skills/upload", {
        method: "POST",
        credentials: "same-origin",
        headers,
        body: fd,
      });
      if (!res.ok) throw new Error((await res.text().catch(() => "")) || res.statusText);
      return res.json() as Promise<{ id: string }>;
    },
    onSuccess: () => {
      invalidateSkills();
      toast.success("Skill uploaded");
    },
    onError: (e: Error) => toast.error(e.message || "Upload failed"),
  });
}

export function useDeleteSkill() {
  return useMutation({
    mutationFn: (id: string) => api.del<void>(`/skills/${id}`),
    onSuccess: () => {
      invalidateSkills();
      toast.success("Skill deleted");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to delete skill"),
  });
}
