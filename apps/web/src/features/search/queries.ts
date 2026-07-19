// Global search — one debounced react-query hook over GET /api/search.
import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api";

export type SearchType = "agent" | "loop" | "session" | "kb";

export interface SearchHit {
  type: SearchType;
  id: string;
  label: string;
  sublabel: string;
}

/** Debounce a rapidly-changing value (search input) by `ms`. */
export function useDebounced<T>(value: T, ms = 250): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

export function useSearch(q: string) {
  return useQuery({
    queryKey: ["search", q],
    queryFn: () => api.get<{ results: SearchHit[] }>(`/search?q=${encodeURIComponent(q)}`),
    enabled: q.length > 0,
    select: (d) => d.results,
  });
}
