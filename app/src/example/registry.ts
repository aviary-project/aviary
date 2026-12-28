// The registry of the example installation: what its spaces have, as the
// API lists, registers, replaces, deletes and checks it for a space's
// editors, and the secret stores of the spaces.
import {
  type AgentDraft,
  type Check,
  type Header,
  type Kind as KindName,
  kinds as resources,
  type McpServerDraft,
  type MemberDraft,
  type ProviderDraft,
  type SecretStore,
  type SecretStoreDraft,
  type StoreCheck,
  together,
  type Value,
} from "../client/api.ts";
import { stopped } from "./a2a.ts";
import { forbidden, type Handler, notFound, refused } from "./answer.ts";
import { tell } from "./events.ts";
import {
  ada,
  agents,
  mcpServers,
  me,
  members,
  missingKeys,
  providers,
  secretStores,
  spaces,
} from "./installation.ts";
import { sessions, turns } from "./sessions.ts";

// What the registry keeps of a kind, each by its name in a space.
interface Kept {
  space: string;
  name: string;
  declared?: boolean;
  user?: string;
  group?: string;
  role?: string;
  vault?: SecretStore["vault"];
  transport?: string;
  url?: string;
  headers?: Header[];
  api_key?: Value;
  created_at?: string;
  updated_at?: string;
}

// How the registry keeps a kind: where, by which name it tells of one, and
// what is the kind's own.
interface Kind<Draft> {
  all: Kept[];
  // The name of its events, unless the space tells of it, and of their list with
  // an s.
  event: string;
  ofSpace?: boolean;
  // What the API keeps of a draft beside its names, or its refusal of the draft.
  taken: (
    draft: Draft,
    name: string,
  ) => Omit<Kept, "space" | "name"> | Response;
  // What deleting one does besides.
  gone?: (kept: Kept) => void;
  // What a check of a draft finds, and of one that is kept if that is another.
  checked?: (draft: Draft) => Check | Response;
  checkedAs?: (kept: Kept) => StoreCheck;
}

const kinds: Record<
  string,
  | Kind<ProviderDraft>
  | Kind<McpServerDraft>
  | Kind<AgentDraft>
  | Kind<MemberDraft>
  | Kind<SecretStoreDraft>
> = {
  members: {
    all: members,
    event: "member",
    ofSpace: true,
    taken: ({ role }: MemberDraft, name) => {
      const [kind, who] = name.split(/\/(.*)/s);
      return {
        ...(kind === "groups" ? { group: who } : { user: who }),
        ...(name === `users/${me.user}` && { person: ada }),
        role,
        added_by: ada,
      };
    },
  } satisfies Kind<MemberDraft>,
  "secret-stores": {
    all: secretStores,
    event: "secret_store",
    ofSpace: true,
    taken: ({ vault }: SecretStoreDraft) => {
      if (!vault.token)
        return refused(400, "invalid", "vault.token has no value");
      const { address, mount, path } = vault;
      return (
        taken({ url: address }) ?? {
          vault: {
            address,
            mount: mount || "secret",
            path,
            token: { secret: { stored: true } },
          },
        }
      );
    },
    checkedAs: checkStore,
  } satisfies Kind<SecretStoreDraft>,
  "model-providers": {
    all: providers,
    event: "model_provider",
    taken: (draft: ProviderDraft) =>
      taken(draft) ?? {
        url: draft.url,
        ...values(draft),
        ...(draft.auth && { auth: draft.auth }),
      },
    checked: (draft: ProviderDraft) => models(draft.url),
  } satisfies Kind<ProviderDraft>,
  "mcp-servers": {
    all: mcpServers,
    event: "mcp_server",
    taken: (draft: McpServerDraft) => {
      if (draft.transport === "stdio") {
        if (!draft.command?.trim()) {
          return refused(400, "invalid", "a server over stdio needs a command");
        }
        const { command, args, env } = draft;
        return {
          transport: "stdio",
          command,
          ...(args?.length && { args }),
          ...(env && Object.keys(env).length > 0 && { env }),
        };
      }
      return (
        taken({ ...draft, url: draft.url ?? "" }) ?? {
          transport: "http",
          url: draft.url,
          ...values(draft),
          ...(draft.auth && { auth: draft.auth }),
        }
      );
    },
    checked: (draft: McpServerDraft) =>
      draft.transport === "stdio"
        ? refused(400, "invalid_request", "a server over stdio is not checked")
        : tools(draft.url ?? ""),
  } satisfies Kind<McpServerDraft>,
};

// The harnesses of the example installation.
export const harnesses = ["claude-code", "codex", "opencode"];

kinds.agents = {
  all: agents,
  event: "agent",
  taken: (draft: AgentDraft) => {
    const invalid = (message: string) => refused(400, "invalid", message);
    if (draft.harness && !harnesses.includes(draft.harness)) {
      return invalid(`no harness named "${draft.harness}"`);
    }
    if (!draft.model?.trim()) return invalid("an agent needs a model");
    const { examples = [], look = "" } = draft;
    if (
      examples.length > 6 ||
      examples.some((one) => !one.trim() || one.length > 500)
    ) {
      return invalid("an agent has at most 6 examples of 500 characters");
    }
    if (look.length > 64) return invalid("look must have at most 64 bytes");
    return {
      ...(draft.display_name && { display_name: draft.display_name }),
      ...(draft.description && { description: draft.description }),
      harness: draft.harness,
      ...(draft.instructions && { instructions: draft.instructions }),
      provider: draft.provider,
      model: draft.model.trim(),
      ...(draft.mcp_servers?.length && { mcp_servers: draft.mcp_servers }),
      ...(draft.a2ui && { a2ui: true }),
      ...(examples.length > 0 && { examples }),
      ...(look && { look }),
    };
  },
  // Its turns stop, and its sessions end with it.
  gone: (agent: Kept) => {
    for (const session of sessionsOf(agent)) {
      for (const turn of turns.get(session.id) ?? []) stopped.add(turn.id);
      session.ended_at ??= new Date().toISOString();
      delete session.sandbox;
    }
  },
} as unknown as Kind<ProviderDraft>;

const sessionsOf = (agent: Kept) =>
  sessions.filter(
    (session) => session.space === agent.space && session.agent === agent.name,
  );

// Derive the counts from the same records that the session lists use.
function withSessions<T extends Kept>(agent: T) {
  const open = sessionsOf(agent).filter((session) => !session.ended_at).length;
  return open ? { ...agent, open_sessions: open } : agent;
}

// Answers the requests that read, register, replace, delete and check what
// the spaces have, and that check their secret stores.
export const register: Handler = (url, init) => {
  const method = init?.method ?? "GET";
  if (method === "GET" && url.pathname === "/v1/harnesses") {
    return Response.json({
      harnesses: harnesses.map((name) => ({ name })),
    });
  }
  const asked =
    /^\/v1\/spaces\/([^/]+)\/(members|secret-stores|model-providers|mcp-servers|agents)(?:\/((?:(?:users|groups)\/)?[^/]+?))?(\/check)?$/.exec(
      url.pathname,
    );
  if (!asked) return null;
  const space = decodeURIComponent(asked[1]!);
  // A draft is checked without its name.
  const draft = asked[3] === "check" && !asked[4];
  const name = draft ? "" : decodeURIComponent(asked[3] ?? "");
  const of = spaces.find((other) => other.name === space);
  if (!of) return notFound(`no space named "${space}" that you may use`);
  const listed = asked[2]!.replaceAll("-", "_") as KindName;
  const agent = listed === "agents";
  const member = listed === "members";
  if (member && !owns(space)) return forbidden();
  const kind = kinds[asked[2]!] as Kind<ProviderDraft & McpServerDraft>;
  if (method === "GET" && !name) {
    const all = kind.all
      .filter((one) => one.space === space)
      .sort((a, b) => (a.name < b.name ? -1 : 1));
    return Response.json({
      [`${kind.event}s`]: agent ? all.map(withSessions) : all,
    });
  }
  const at = kind.all.findIndex(
    (other) => other.space === space && other.name === name,
  );
  const had = kind.all[at];
  // Whoever has a role in a space reads what it has registered.
  if (method === "GET") {
    if (!had) return notFound("no such resource");
    // What an agent's sessions used, summed.
    const used = agent ? sessionsOf(had).flatMap((one) => one.usage ?? []) : [];
    return Response.json(
      {
        ...(agent ? withSessions(had) : had),
        ...(used.length > 0 && { usage: together(used) }),
      },
      { headers: { etag: version(had) } },
    );
  }
  if (!edits(space)) return forbidden();
  const body = () =>
    JSON.parse(String(init?.body)) as ProviderDraft &
      McpServerDraft &
      Partial<SecretStoreDraft> & { harness?: string };
  const conditions = new Headers(init?.headers);
  const match = conditions.get("if-match");
  const changed =
    match !== null && (!had || match !== version(had))
      ? refused(412, "changed", "it changed since you read it")
      : undefined;
  // What only resources change, no request does, nor checks as it would be.
  const locked =
    had?.declared || !of.editable.includes(listed)
      ? refused(409, "declared", `only ${resources[listed]} resources do that`)
      : undefined;
  if (method === "POST") {
    if (draft && locked) return locked;
    const one = draft ? body() : had;
    if (!one) return notFound("no such resource");
    if (kind.checkedAs) return Response.json(kind.checkedAs(one as Kept));
    const found = kind.checked!(one as ProviderDraft & McpServerDraft);
    return found instanceof Response ? found : Response.json(found);
  }
  if (locked) return locked;
  if (
    member &&
    !me.admin &&
    had?.role === "owner" &&
    (method === "DELETE" || (body() as { role?: string }).role !== "owner") &&
    !kind.all.some(
      (other) =>
        other.space === space && other !== had && other.role === "owner",
    )
  )
    return refused(
      403,
      "forbidden",
      "only an administrator removes the last owner of a space, or gives them another role",
    );
  const told = (event: string, data: object) =>
    kind.ofSpace ? tell(space, "space", of) : tell(space, event, data);
  if (method === "PUT") {
    if (had && conditions.get("if-none-match") === "*") {
      return refused(412, "exists", "there is one of the name already");
    }
    if (changed) return changed;
    if (!member && !/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(name)) {
      return refused(400, "invalid", "a name has letters, digits and dashes");
    }
    const draft = body();
    // A stored secret goes nowhere else than where it was stored for.
    const stored = [
      draft.api_key,
      draft.vault?.token,
      ...(draft.headers ?? []),
    ].some((value) => value && "secret" in value && "stored" in value.secret);
    if (stored && (!had || placeOf(had) !== placeOf(draft))) {
      return refused(
        400,
        "invalid",
        "a stored value must be given again: where it goes has changed",
      );
    }
    const kept = kind.taken(draft, name);
    if (kept instanceof Response) return kept;
    const { harness } = (had ?? {}) as { harness?: string };
    if (harness && draft.harness && draft.harness !== harness) {
      return refused(400, "invalid", "an agent's harness does not change");
    }
    const now = new Date().toISOString();
    const put: Kept = {
      space,
      name,
      ...kept,
      ...(harness && { harness }),
      created_at: had?.created_at ?? now,
      updated_at: now,
    };
    if (had) kind.all[at] = put;
    else kind.all.push(put);
    told(kind.event, put);
    return Response.json(agent ? withSessions(put) : put, {
      status: had ? 200 : 201,
    });
  }
  if (method === "DELETE") {
    if (!had) return notFound("no such resource");
    if (changed) return changed;
    kind.gone?.(had);
    kind.all.splice(at, 1);
    told("deleted", { kind: kind.event, name });
    return new Response(null, { status: 204 });
  }
  return null;
};

// What a check of a secret store finds: whether it has the keys that the values
// of its space's providers and MCP servers name.
function checkStore({ space, name: store }: Kept): StoreCheck {
  const named = [
    ...providers.filter((provider) => provider.space === space),
    ...mcpServers.filter((server) => server.space === space),
  ].flatMap((resource) =>
    [
      ...("api_key" in resource && resource.api_key ? [resource.api_key] : []),
      ...(resource.headers ?? []),
    ].flatMap((value) =>
      "store_ref" in value && value.store_ref.name === store
        ? value.store_ref.key
        : [],
    ),
  );
  return {
    reached: true,
    keys: [...new Set(named)]
      .toSorted()
      .map((key) => ({ key, present: !missingKeys.includes(key) })),
  };
}

// Where the secrets of something that is kept go.
function placeOf({ url, vault }: Pick<Kept, "url" | "vault">): string {
  const { address, mount, path } = vault ?? {};
  return JSON.stringify([url, address, mount || "secret", path]);
}

// The version of something that is kept, as the API tells it: when it was
// updated, in microseconds.
function version(kept: Kept): string {
  return `"${Date.parse(kept.updated_at ?? "") * 1000}"`;
}

const edits = (space: string) => owns(space) || me.roles?.[space] === "editor";

const owns = (space: string) => me.admin || me.roles?.[space] === "owner";

// The refusal of what an endpoint at a URL lacks, if the API would not
// take it.
function taken(draft: Pick<ProviderDraft, "url">): Response | undefined {
  const invalid = (message: string) => refused(400, "invalid", message);
  let url: URL;
  try {
    url = new URL(draft.url);
  } catch {
    return invalid("url must be a URL");
  }
  if (!["https:", "http:"].includes(url.protocol)) {
    return invalid("url must begin with https:// or http://");
  }
  if (url.hostname.endsWith(".forbidden.example.com")) {
    return refused(
      400,
      "host_not_allowed",
      `the installation does not allow the host ${url.hostname}`,
    );
  }
  return undefined;
}

// The key and the headers that the API keeps of a draft: its secrets are
// stored, and not shown again.
function values(draft: {
  headers?: Header[];
  api_key?: Value;
}): Pick<Kept, "headers" | "api_key"> {
  const stored = <Kind extends Value>(value: Kind): Kind =>
    "secret" in value && "value" in value.secret
      ? { ...value, secret: { stored: true } }
      : value;
  return {
    ...(draft.headers?.length && {
      headers: draft.headers.map((header): Header => stored(header)),
    }),
    ...(draft.api_key && { api_key: stored(draft.api_key) }),
  };
}

function hostOf(address: string): string {
  try {
    return new URL(address).hostname;
  } catch {
    return "";
  }
}

const unanswered: Check = {
  reached: false,
  reason: "the endpoint did not answer within 10 seconds",
};

// What a check of the provider at the address finds: the example's
// endpoints list their models, one refuses to, and one is not reached.
function models(address: string): Check {
  const listed: Record<string, string[]> = {
    "api.openai.com": ["gpt-5.2", "gpt-5.2-mini", "o5"],
    "api.anthropic.com": [
      "claude-haiku-5-5",
      "claude-opus-5-5",
      "claude-sonnet-5-5",
    ],
    localhost: ["coder-small", "qwen3-coder"],
    "llm-gateway.example.com": ["gpt-5.2", "claude-sonnet-5-5", "qwen3-coder"],
  };
  const host = hostOf(address);
  if (host in listed) {
    return { reached: true, status: 200, models: listed[host] };
  }
  if (host === "denied.example.com") {
    return {
      reached: true,
      status: 401,
      reason: "the endpoint did not list its models",
      message: "Incorrect API key provided",
    };
  }
  return unanswered;
}

// What a check of the MCP server at the address finds: the example's
// gateway serves a server under each path, with as many tools as the path
// has letters, but one that it does not reach and one that refuses.
function tools(address: string): Check {
  if (hostOf(address) !== "mcp.example.com") return unanswered;
  const name = new URL(address).pathname.slice(1);
  if (name === "status-page") return unanswered;
  if (name === "wiki") {
    return {
      reached: true,
      status: 200,
      reason: "the server listed no tools",
      message: "the server behind the gateway is down",
    };
  }
  return {
    reached: true,
    status: 200,
    tools: Array.from(name, (_, nth) => `${name}_${nth + 1}`),
  };
}
