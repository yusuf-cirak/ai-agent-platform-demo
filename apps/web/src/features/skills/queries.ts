// Skills domain data layer — a skill is a named prompt fragment bound to agents.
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
}

export interface SkillBody {
  name: string;
  prompt: string;
}

export function useSkills() {
  return useQuery({
    queryKey: queryKeys.skills,
    queryFn: () => api.get<Skill[]>("/skills"),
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
