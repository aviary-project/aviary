import { queryOptions } from "@tanstack/react-query";
import type { Api, Check, McpServer, Provider } from "../../client/api.ts";

// Checks run a few at a time: each takes as long as its endpoint, a browser
// has few connections to a server, and what the person does next needs
// one.
const together = 3;
let running = 0;
const waiting: (() => void)[] = [];

async function inTurn<Found>(check: () => Promise<Found>): Promise<Found> {
  if (running >= together) {
    await new Promise<void>((turn) => waiting.push(turn));
  }
  running++;
  try {
    return await check();
  } finally {
    running--;
    waiting.shift()?.();
  }
}

// What a check of a provider finds, as the list of providers shows it: of
// the provider as it is kept, again once it changes, and no more often
// than every few minutes.
export const providerCheckQuery = (api: Api, provider: Provider) =>
  queryOptions({
    queryKey: [
      "provider-check",
      provider.space,
      provider.name,
      provider.updated_at,
    ],
    queryFn: ({ signal }) =>
      inTurn(() => api.providers(provider.space).check(provider.name, signal)),
    staleTime: 5 * 60_000,
  });

// What a check of an MCP server at a URL finds, likewise.
export const serverCheckQuery = (api: Api, server: McpServer) =>
  queryOptions({
    queryKey: [
      "mcp-server-check",
      server.space,
      server.name,
      server.updated_at ?? "",
    ],
    queryFn: ({ signal }) =>
      inTurn(() => api.mcpServers(server.space).check(server.name, signal)),
    staleTime: 5 * 60_000,
  });

// How a check went: whether the endpoint is well, which is that it
// answered and listed what it has, what to say of it in a few words, and
// what it said itself if it refused.
export function outcome(
  check: Check,
  listed: "models" | "tools",
): { well: boolean; says: string; said?: string } {
  const has = check[listed] ?? [];
  const one = listed.slice(0, -1);
  if (!check.reached) {
    return {
      well: false,
      says: sentence(`Not reached: ${check.reason ?? ""}`),
    };
  }
  if (has.length > 0) {
    return {
      well: true,
      says: `Reached: ${has.length === 1 ? `1 ${one}` : `${has.length} ${listed}`}`,
    };
  }
  return {
    well: false,
    says: sentence(
      `Reached, but it lists no ${listed}: ${check.reason ?? (check.status ? `HTTP ${check.status}` : "")}`,
    ),
    said: check.message,
  };
}

// The text without the colon that nothing follows.
function sentence(text: string): string {
  return text.replace(/: $/, "");
}
