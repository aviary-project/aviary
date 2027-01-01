// The keys of the example installation's spaces, the personal tokens of its people, and who
// changed what there, as the API lists, makes and ends them.
import type {
  Audit,
  AuditEntry,
  Key,
  KeyDraft,
  Principal,
  Token,
  TokenDraft,
} from "../client/api.ts";
import { forbidden, type Handler, notFound, refused } from "./answer.ts";
import { tell } from "./events.ts";
import { ada, agents, me, slackBot, spaces } from "./installation.ts";
import { personOf } from "./members.ts";
import { sessions } from "./sessions.ts";

const minutes = 60_000;
const days = 24 * 60 * minutes;
const after = (ms: number) => new Date(Date.now() + ms).toISOString();

const minseo = personOf("minseo.park");
const jiwoo = personOf("jiwoo.han");

const kept = (
  space: string,
  name: string,
  own: string,
  rest: Partial<Key> & { ends?: number; used?: number; made?: number },
): Key => {
  const { ends, used, made = 20, ...more } = rest;
  return {
    id: `5c1f0a72-3d84-4b19-9e60-${own
      .padEnd(12, "0")
      .toLowerCase()
      .replace(/[^0-9a-f]/g, "7")}`,
    space,
    name,
    role: "user",
    begins: `avk_${own}`,
    ...(ends !== undefined && { expires_at: after(ends * days) }),
    ...(used !== undefined && { used_at: after(-used * minutes) }),
    created_by: ada,
    created_at: after(-made * days),
    updated_at: after(-made * days),
    ...more,
  };
};

// Keys of every kind: narrowed to agents, about to end, one that builds agents, one that
// has fewer sessions at once, and one that has ended.
// prettier-ignore
export const keys: Key[] = [
  kept("payments", "slack-bot", "7Qx2", { id: slackBot.id, agents: ["refund-helper", "invoice-checker"], ends: 82, used: 1 }),
  kept("payments", "ci-review", "kT9f", { agents: ["payments-engineer"], ends: 3, used: 12, created_by: minseo }),
  kept("payments", "agent-pipeline", "Zp4c", { role: "editor", ends: 340, used: 370, created_by: minseo }),
  kept("payments", "usage-export", "m1Vd", { role: "editor", max_active_sessions: 2, used: 1500 }),
  kept("payments", "hackathon", "R8we", { ends: -9, used: 30_000, created_by: minseo, made: 60 }),
  kept("platform", "slack-bot", "h3Lm", { ends: 41, used: 4, created_by: minseo }),
  kept("research", "paper-digest", "Bv6t", { ends: 12, used: 640, created_by: jiwoo }),
];

const token = (
  name: string,
  own: string,
  rest: Partial<Token> & { ends?: number; used?: number },
): Token => {
  const { ends, used, ...more } = rest;
  return {
    id: `9d2e7b16-0c55-4a8f-b3d1-${own
      .padEnd(12, "0")
      .toLowerCase()
      .replace(/[^0-9a-f]/g, "7")}`,
    name,
    role: "user",
    begins: `avp_${own}`,
    ...(ends !== undefined && { expires_at: after(ends * days) }),
    ...(used !== undefined && { used_at: after(-used * minutes) }),
    created_at: after(-20 * days),
    person: ada,
    ...more,
  };
};

// Everyone's personal tokens, of whom one has not signed in for long.
// prettier-ignore
export const tokens: Token[] = [
  token("laptop-scripts", "Hc4e", { ends: 71, used: 130 }),
  token("agent-sync", "w8Rt", { role: "editor", ends: 5, used: 4400 }),
  token("weekly-report", "2mQz", { used: 8700 }),
  token("old-macbook", "Jd7k", { ends: -30, used: 160_000 }),
  token("release-notes", "Xq5n", { ends: 60, used: 25, person: minseo }),
  token("notebook", "f0Ua", { used: 52_000, person: personOf("kai.ito"), paused: true }),
];

let told = 0;
const entry = (
  ago: number,
  by: Principal | string,
  space: string,
  action: AuditEntry["action"],
  kind: string,
  name: string,
  rest: Partial<AuditEntry> = {},
): AuditEntry => ({
  id: `7b40c9e8-51d3-4f27-8a96-${String(++told).padStart(12, "0")}`,
  at: after(-ago * minutes),
  space,
  ...(typeof by === "string" ? { resource: by } : { by }),
  action,
  kind,
  name,
  ...rest,
});

const pipeline: Principal = {
  id: keys[2]!.id,
  kind: "key",
  name: "agent-pipeline",
};

// What was changed, the newest first: by people, a key and a resource.
// prettier-ignore
export const changes: AuditEntry[] = [
  entry(35, ada, "payments", "create", "keys", "slack-bot", { after: { role: "user", agents: ["refund-helper", "invoice-checker"], begins: "avk_7Qx2", expires_at: keys[0]!.expires_at } }),
  entry(210, minseo, "payments", "update", "members", "users/jiwoo.han", { before: { role: "user" }, after: { role: "editor" } }),
  entry(290, pipeline, "payments", "update", "agents", "payments-engineer", {
    before: { model: "coder-small", instructions: "Read the whole change before you say anything.\nAnswer in English.\n" },
    after: { model: "gpt-5.2", instructions: "Read the whole change before you say anything.\nAnswer in the language of the question.\nName the file and the line of each finding.\n" },
  }),
  entry(340, ada, "payments", "answer", "sessions", sessions.find(({ owner }) => owner.id === slackBot.id)!.id, { owner: slackBot, agent: "refund-helper" }),
  entry(1500, "Member/payments-oncall", "payments", "update", "members", "groups/payments-oncall", { before: { role: "user" }, after: { role: "editor" } }),
  entry(1610, ada, "payments", "stop", "sessions", sessions.find(({ agent }) => agent === "ledger-auditor")!.id, { owner: jiwoo, agent: "ledger-auditor" }),
  entry(1680, ada, "payments", "delete", "keys", "old-bot", { before: { role: "user", begins: "avk_c2Yn" } }),
  entry(2900, minseo, "payments", "update", "keys", "ci-review", { before: { begins: "avk_Wd1r" }, after: { begins: "avk_kT9f", expires_at: keys[1]!.expires_at, replaced: [{ begins: "avk_Wd1r", expires_at: after(-1460 * minutes) }] } }),
  entry(3100, minseo, "payments", "update", "model_providers", "openai", { before: { api_key: { secret: { stored: true } } }, after: { api_key: { secret: { stored: true } } } }),
  entry(3300, ada, "payments", "create", "secret_stores", "vault", { after: { vault: { address: "https://vault.example.com", mount: "secret", path: "payments/aviary", token: { secret: { stored: true } } } } }),
  entry(4400, ada, "payments", "create", "mcp_servers", "stripe", { after: { transport: "http", url: "https://mcp.stripe.com" } }),
  entry(60, minseo, "platform", "update", "agents", "reviewer", { before: { model: "gpt-5" }, after: { model: "gpt-5.2" }, credential: "release-notes" }),
  entry(1700, ada, "", "create", "tokens", "agent-sync", { after: { role: "editor", begins: "avp_w8Rt" }, owner: ada }),
].toSorted((a, b) => b.at.localeCompare(a.at));

const audited = (
  space: string,
  action: AuditEntry["action"],
  kind: string,
  name: string,
  rest: Partial<AuditEntry> = {},
) => changes.unshift(entry(0, ada, space, action, kind, name, rest));

const letters =
  "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz";
const secretOf = (prefix: string) =>
  prefix +
  Array.from(
    crypto.getRandomValues(new Uint8Array(49)),
    (one) => letters[one % 62],
  ).join("");

// Nothing that is made now has ended already.
const past = (at?: string) => at !== undefined && Date.parse(at) <= Date.now();
const tooEarly = () =>
  refused(400, "invalid_request", "expires_at is in the past");

const page = <One extends { id: string }>(
  all: One[],
  url: URL,
  limit: number,
) => {
  const before = url.searchParams.get("before");
  const from = before ? all.findIndex(({ id }) => id === before) + 1 : 0;
  return {
    some: all.slice(from, from + limit),
    more: from + limit < all.length,
  };
};

const begins = (sought: string, one: { begins: string; name: string }) =>
  one.name.includes(sought.toLowerCase()) ||
  one.begins.startsWith(sought) ||
  sought.startsWith(one.begins);

const version = (key: Key) => `"${Date.parse(key.updated_at) * 1000}"`;

// Why a person who has ten tokens makes no other.
const full =
  "you can have 10 personal tokens at most: revoke one to make another";

// Answers for the keys of the spaces and the tokens of people.
export const mint: Handler = (url, init) => {
  const method = init?.method ?? "GET";
  const body = <T>() => JSON.parse(String(init?.body ?? "{}")) as T;
  const sought = url.searchParams.get("q") ?? "";
  const limit = Number(url.searchParams.get("limit") ?? 20);
  if (url.pathname === "/v1/keys" || url.pathname === "/v1/tokens") {
    if (!me.admin) return forbidden();
    if (url.pathname === "/v1/keys") {
      const found = keys.filter((one) => begins(sought, one));
      const { some, more } = page(found, url, limit);
      return Response.json({ keys: some, more, max_active_sessions: 10 });
    }
    const found = tokens.filter(
      (one) =>
        begins(sought, one) ||
        one.person!.name.toLowerCase().includes(sought.toLowerCase()),
    );
    const { some, more } = page(found, url, limit);
    return Response.json({ tokens: some, more });
  }
  const anyones = /^\/v1\/tokens\/([^/]+)$/.exec(url.pathname);
  const mine = /^\/v1\/me\/tokens(?:\/([^/]+))?$/.exec(url.pathname);
  if (anyones || mine) {
    if (anyones && !me.admin) return forbidden();
    const own = tokens.filter(({ person }) => person!.id === me.id);
    if (mine && method === "GET")
      return Response.json({
        tokens: own
          .toSorted((a, b) => a.name.localeCompare(b.name))
          .map((one) => ({ ...one, person: undefined })),
        unavailable: own.length >= 10 ? full : undefined,
      });
    if (method === "POST") {
      const draft = body<TokenDraft>();
      if (own.length >= 10) return refused(409, "tokens_full", full);
      if (own.some(({ name }) => name === draft.name))
        return refused(409, "exists", "you have a token of this name");
      if (past(draft.expires_at)) return tooEarly();
      const secret = secretOf("avp_");
      const made: Token = {
        ...token(draft.name, secret.slice(4, 8), {}),
        ...draft,
        id: crypto.randomUUID(),
        created_at: after(0),
        person: ada,
      };
      tokens.unshift(made);
      audited("", "create", "tokens", made.name, {
        after: { role: made.role, begins: made.begins },
        owner: ada,
      });
      return Response.json({ ...made, secret }, { status: 201 });
    }
    const which = decodeURIComponent((anyones ?? mine)![1] ?? "");
    const at = tokens.findIndex((one) =>
      anyones ? one.id === which : own.includes(one) && one.name === which,
    );
    if (at < 0) return notFound("no such resource");
    const [gone] = tokens.splice(at, 1);
    audited("", "delete", "tokens", gone!.name, {
      before: { role: gone!.role, begins: gone!.begins },
      owner: gone!.person,
    });
    return new Response(null, { status: 204 });
  }

  const asked = /^\/v1\/spaces\/([^/]+)\/keys(?:\/([^/]+)(\/rotate)?)?$/.exec(
    url.pathname,
  );
  if (!asked) return null;
  const space = decodeURIComponent(asked[1]!);
  const its = spaces.find(({ name }) => name === space);
  if (!its) return notFound(`no space named "${space}" that you may use`);
  if (!me.admin && its.role !== "owner") return forbidden();
  const all = keys.filter((one) => one.space === space);
  if (!asked[2])
    return Response.json({
      keys: all.toSorted((a, b) => a.name.localeCompare(b.name)),
      max_active_sessions: 10,
    });
  const name = decodeURIComponent(asked[2]);
  const had = all.find((one) => one.name === name);
  const answer = (key: Key, status = 200) => {
    tell(space, "space", its);
    return Response.json(key, { status, headers: { etag: version(key) } });
  };
  if (method === "GET")
    return had
      ? Response.json(had, { headers: { etag: version(had) } })
      : notFound("no such resource");
  const conditions = new Headers(init?.headers);
  const match = conditions.get("if-match");
  if (match !== null && (!had || match !== version(had)))
    return refused(412, "changed", "it changed since you read it");
  if (method === "DELETE") {
    if (!had) return notFound("no such resource");
    keys.splice(keys.indexOf(had), 1);
    audited(space, "delete", "keys", name, {
      before: { role: had.role, begins: had.begins },
    });
    tell(space, "space", its);
    return new Response(null, { status: 204 });
  }
  if (!its.editable.includes("keys"))
    return refused(409, "declared", "the space's keys are locked");
  if (asked[3]) {
    if (!had) return notFound("no such resource");
    const { expires_at, end_now } = body<{
      expires_at?: string;
      end_now?: boolean;
    }>();
    if (past(expires_at)) return tooEarly();
    const secret = secretOf("avk_");
    const { begins: old } = had;
    had.replaced = end_now
      ? undefined
      : [{ begins: old, expires_at: after(days) }];
    had.begins = secret.slice(0, 8);
    had.expires_at = expires_at;
    had.used_at = undefined;
    had.updated_at = after(0);
    audited(space, "update", "keys", name, {
      before: { begins: old },
      after: { begins: had.begins, expires_at, replaced: had.replaced },
    });
    return answer({ ...had, secret });
  }
  const draft = body<KeyDraft>();
  if (had && conditions.get("if-none-match") === "*")
    return refused(412, "exists", "there is one of the name already");
  if (had) {
    had.role = draft.role;
    had.agents = draft.agents;
    had.max_active_sessions = draft.max_active_sessions;
    had.updated_at = after(0);
    audited(space, "update", "keys", name, { after: { role: had.role } });
    return answer(had);
  }
  const unknown = draft.agents?.find(
    (agent) => !agents.some((one) => one.space === space && one.name === agent),
  );
  if (unknown)
    return refused(400, "invalid_request", `the space has no agent ${unknown}`);
  if (past(draft.expires_at)) return tooEarly();
  const secret = secretOf("avk_");
  const made: Key = {
    ...kept(space, name, secret.slice(4, 8), { made: 0 }),
    ...draft,
    id: crypto.randomUUID(),
  };
  keys.push(made);
  audited(space, "create", "keys", name, {
    after: { role: made.role, begins: made.begins },
  });
  return answer({ ...made, secret }, 201);
};

// Answers who changed what.
export const recount: Handler = (url, init) => {
  const asked = /^\/v1\/(?:spaces\/([^/]+)\/)?audit$/.exec(url.pathname);
  if (!asked || (init?.method ?? "GET") !== "GET") return null;
  const space = asked[1] && decodeURIComponent(asked[1]);
  const role = spaces.find(({ name }) => name === space)?.role;
  if (!me.admin && role !== "owner" && role !== "editor") return forbidden();
  const connections = [
    "agents",
    "model_providers",
    "mcp_servers",
    "secret_stores",
  ];
  const given = url.searchParams.getAll("kind");
  if (
    !me.admin &&
    role === "editor" &&
    given.some((kind) => !connections.includes(kind))
  )
    return forbidden();
  const only =
    given.length > 0
      ? given
      : !me.admin && role === "editor"
        ? connections
        : undefined;
  const sought = (url.searchParams.get("q") ?? "").toLowerCase();
  const name = url.searchParams.get("name");
  const found = changes.filter(
    (one) =>
      (!space || one.space === space) &&
      (!only || only.includes(one.kind)) &&
      (!name || one.name === name) &&
      [one.name, one.agent, one.credential, one.by?.name, one.owner?.name].some(
        (text) => text?.toLowerCase().includes(sought),
      ),
  );
  const { some, more } = page(
    found,
    url,
    Number(url.searchParams.get("limit") ?? 20),
  );
  return Response.json({ entries: some, more } satisfies Audit);
};
