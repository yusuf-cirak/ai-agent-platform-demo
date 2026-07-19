// Connectors domain data layer — mirrors agents/queries.ts.
// Connectors = the integration layer: remote MCP servers (http/sse/stdio) + declarative app connectors.
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { queryClient, queryKeys } from "@/lib/query";
import type { CatalogEntry } from "@/types/api";

// Configured connector row — bound to store.Connector JSON.
export interface Connector {
  id: string;
  org_id: string;
  name: string;
  url: string;
  transport: string; // app | http | sse | stdio
  command: string;
  args: string[] | null;
  has_auth: boolean;
}

// POST /connectors body — one shape, three ways to fill it (see createConnector in the backend):
//  • from catalog:  { catalog_key, params } — params keyed by the entry's param keys (secret = api keys)
//  • raw http/sse:  { name, transport, url, headers? }
//  • raw stdio:     { name, transport:"stdio", command, args }
export interface AddConnectorBody {
  name?: string;
  transport?: string;
  url?: string;
  catalog_key?: string;
  params?: Record<string, string>;
  headers?: Record<string, string>;
  command?: string;
  args?: string[];
}

export interface TestResult {
  ok: boolean;
  detail: string;
}

export function useConnectors() {
  return useQuery({
    queryKey: queryKeys.connectors,
    queryFn: () => api.get<Connector[]>("/connectors"),
  });
}

export function useCatalog(source: string) {
  return useQuery({
    queryKey: queryKeys.catalog(source),
    queryFn: () => api.get<CatalogEntry[]>(`/connectors/catalog?source=${source}`),
  });
}

export function useAddConnector() {
  return useMutation({
    mutationFn: (body: AddConnectorBody) => api.post<{ id: string }>("/connectors", body),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.connectors });
      toast.success("Connector added");
    },
    onError: (e: Error) => toast.error(e.message || "Failed to add connector"),
  });
}

// Health-test a connector. Not invalidating — returns {ok,detail} to render inline.
export function useTestConnector() {
  return useMutation({
    mutationFn: (id: string) => api.post<TestResult>(`/connectors/${id}/test`),
    onError: (e: Error) => toast.error(e.message || "Test failed"),
  });
}
