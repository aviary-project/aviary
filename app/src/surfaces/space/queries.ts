import { queryOptions } from "@tanstack/react-query";
import type { Api, Versioned } from "../../client/api.ts";

// The model providers of a space.
export const providersQuery = (api: Api, space: string) =>
  queryOptions({
    queryKey: ["providers", space],
    queryFn: ({ signal }) => api.providers(space).list(signal),
  });

// The MCP servers of a space.
export const serversQuery = (api: Api, space: string) =>
  queryOptions({
    queryKey: ["mcp-servers", space],
    queryFn: ({ signal }) => api.mcpServers(space).list(signal),
  });

// The secret stores of a space.
export const storesQuery = (api: Api, space: string) =>
  queryOptions({
    queryKey: ["secret-stores", space],
    queryFn: ({ signal }) => api.secretStores(space).list(signal),
  });

// The rules that give callers their roles in a space, which its editors read.
export const rulesQuery = (api: Api, space: string) =>
  queryOptions({
    queryKey: ["access-rules", space],
    queryFn: ({ signal }) => api.accessRules(space).list(signal),
  });

// What a check of a secret store finds, which the space's editors ask for. It
// is asked again whenever the page that shows it opens.
export const storeCheckQuery = (api: Api, space: string, store: string) =>
  queryOptions({
    queryKey: ["store-check", space, store],
    queryFn: ({ signal }) => api.secretStores(space).check(store, signal),
    gcTime: 0,
  });

// A provider as it is when a form of it opens, with its version. It is not
// read again while the form is open, and is read anew for the next. Those
// who only read it see it as the list has it, which follows its changes.
export const providerQuery = (api: Api, space: string, name: string) =>
  queryOptions({
    queryKey: ["provider", space, name],
    queryFn: ({ signal }) => api.providers(space).read(name, signal),
    staleTime: Infinity,
    gcTime: 0,
  });

// An MCP server as it is when a form of it opens, likewise.
export const serverQuery = (api: Api, space: string, name: string) =>
  queryOptions({
    queryKey: ["mcp-server", space, name],
    queryFn: ({ signal }) => api.mcpServers(space).read(name, signal),
    staleTime: Infinity,
    gcTime: 0,
  });

// A secret store and an access rule as they are when a form of them opens,
// likewise.
export const storeQuery = (api: Api, space: string, name: string) =>
  queryOptions({
    queryKey: ["secret-store", space, name],
    queryFn: ({ signal }) => api.secretStores(space).read(name, signal),
    staleTime: Infinity,
    gcTime: 0,
  });

export const ruleQuery = (api: Api, space: string, name: string) =>
  queryOptions({
    queryKey: ["access-rule", space, name],
    queryFn: ({ signal }) => api.accessRules(space).read(name, signal),
    staleTime: Infinity,
    gcTime: 0,
  });

// What those who only read something see of it: as the list has it, which
// follows its changes, or as it was read alone until the list has it. There
// is none once the list, read since, has it no longer.
export function latest<Kept extends { name: string }>(
  list: { data: Kept[]; dataUpdatedAt: number },
  one: { data: Versioned<Kept>; dataUpdatedAt: number },
): Kept | undefined {
  const listed = list.data.find(({ name }) => name === one.data.value.name);
  if (listed) return listed;
  return list.dataUpdatedAt > one.dataUpdatedAt ? undefined : one.data.value;
}
