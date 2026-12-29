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

// The members of a space, whom its owners read, with the people with each role.
export const membersQuery = (api: Api, space: string) =>
  queryOptions({
    queryKey: ["members", space],
    queryFn: ({ signal }) => api.members(space).list(signal),
  });

// The keys of a space, which its owners read, and how many sessions of one can be at work
// at once that does not say so itself.
export const keysQuery = (api: Api, space: string) =>
  queryOptions({
    queryKey: ["keys", space],
    queryFn: ({ signal }) => api.keys(space).list(signal),
  });

// The personal tokens of the caller.
export const tokensQuery = (api: Api) =>
  queryOptions({
    queryKey: ["tokens"],
    queryFn: ({ signal }) => api.tokens(signal),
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

// A secret store as it is when a form of it opens, likewise.
export const storeQuery = (api: Api, space: string, name: string) =>
  queryOptions({
    queryKey: ["secret-store", space, name],
    queryFn: ({ signal }) => api.secretStores(space).read(name, signal),
    staleTime: Infinity,
    gcTime: 0,
  });

// A key as it is when a form of it opens, likewise.
export const keyQuery = (api: Api, space: string, name: string) =>
  queryOptions({
    queryKey: ["key", space, name],
    queryFn: ({ signal }) => api.keys(space).read(name, signal),
    staleTime: Infinity,
    gcTime: 0,
  });

// One member, with more of the people of a group than the list has. What reads the
// list anew reads this one anew too.
export const memberQuery = (api: Api, space: string, name: string) =>
  queryOptions({
    queryKey: ["members", space, name],
    queryFn: ({ signal }) => api.members(space).read(name, signal),
  });

// The role that someone keeps by another member as the one of the name goes, if any. It is
// read for the question whether that goes, and not anew once it is gone.
export const keptRoleQuery = (api: Api, space: string, name: string) =>
  queryOptions({
    queryKey: ["kept-role", space, name],
    queryFn: async ({ signal }) =>
      (await api.members(space).read(name, signal)).value.also ?? null,
    gcTime: 0,
  });

// Whom a space can have for members, by a part of their names.
export const candidatesQuery = (api: Api, space: string, sought: string) =>
  queryOptions({
    queryKey: ["candidates", space, sought],
    queryFn: ({ signal }) => api.members(space).find(sought, signal),
    gcTime: 0,
  });

// What those who only read something see of it: as the list has it, which
// follows its changes, or as it was read alone until the list has it. There
// is none once the list, read since, has it no longer. nameOf tells their names.
export function latest<Kept>(
  list: { data: Kept[]; dataUpdatedAt: number },
  one: { data: Versioned<Kept>; dataUpdatedAt: number },
  nameOf = (kept: Kept) => (kept as { name: string }).name,
): Kept | undefined {
  const name = nameOf(one.data.value);
  const listed = list.data.find((kept) => nameOf(kept) === name);
  if (listed) return listed;
  return list.dataUpdatedAt > one.dataUpdatedAt ? undefined : one.data.value;
}
