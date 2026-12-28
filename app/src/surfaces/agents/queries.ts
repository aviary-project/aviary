import { queryOptions, useQuery } from "@tanstack/react-query";
import { useParams } from "@tanstack/react-router";
import {
  type Api,
  displayName,
  type SessionCounts,
  type SessionStats,
} from "../../client/api.ts";
import { useApi } from "../../shell/queries.ts";

export const agentsQuery = (api: Api, space: string) =>
  queryOptions({
    queryKey: ["agents", space],
    queryFn: ({ signal }) => api.agents(space).list(signal),
  });

// How the sessions of the space and of each of its agents are now.
export const countsQuery = (api: Api, space: string) =>
  queryOptions({
    queryKey: ["counts", space],
    queryFn: ({ signal }) => api.sessionStats(space, signal),
    staleTime: 15_000,
  });

// Those counts by agent. What could not be read is not told as it was.
export const byAgent = (counts: {
  data?: SessionStats;
  isError: boolean;
}): ReadonlyMap<string, SessionCounts> =>
  new Map(
    counts.isError ? [] : counts.data?.agents.map((row) => [row.agent, row]),
  );

// An agent as it is when it is opened, with what its sessions used and its
// version. It is read anew each time it opens.
export const agentQuery = (api: Api, space: string, name: string) =>
  queryOptions({
    queryKey: ["agent", space, name],
    queryFn: ({ signal }) => api.agents(space).read(name, signal),
    staleTime: Infinity,
    gcTime: 0,
  });

// What people call the agent of a session, which can be in another space than
// the window's: by its name until it is read, or if there is none any more.
export function useAgentsName(of: { space: string; agent: string }): string {
  const { space } = useParams({ from: "/window/s/$space" });
  const api = useApi();
  const here = of.space === space;
  const agents = useQuery({ ...agentsQuery(api, space), enabled: here }).data;
  const elsewhere = useQuery({
    ...agentQuery(api, of.space, of.agent),
    enabled: !here,
  }).data?.value;
  const agent = here
    ? agents?.find(({ name }) => name === of.agent)
    : elsewhere;
  return agent ? displayName(agent) : of.agent;
}

// The harnesses that the installation's agents can use.
export const harnessesQuery = (api: Api) =>
  queryOptions({
    queryKey: ["harnesses"],
    queryFn: ({ signal }) => api.harnesses(signal),
    staleTime: Infinity,
  });
