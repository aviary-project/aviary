// A client of an installation's API under /v1. The types are the API's
// responses, as its reference describes them.
import { EventSourceParserStream } from "eventsource-parser/stream";
import type { Fetch } from "../platform/platform.ts";
import { addressed, bodyPath } from "./bodies.ts";
import { limited } from "./limited.ts";

// How people sign in to the API.
export interface Auth {
  // The identity providers whose tokens the API takes, and what to call them.
  // Without one, it takes only keys.
  issuers: { name: string; url: string }[];
  // The client of one of them with which command-line tools sign people
  // in, if the installation names one.
  cli?: { issuer: string; client_id: string; scopes?: string[] };
}

// Who calls the API: who opened a session, sent a message or stopped a turn.
export interface Principal {
  // The same whatever it calls with.
  id: string;
  // "admin" is the administrator who calls with a master key, and "key" the key of a
  // space, which is a caller of its own.
  kind: "person" | "admin" | "key";
  name: string;
}

// Who the API takes the caller for.
export interface Me extends Principal {
  // Of a person, the identity provider, and their ID there.
  issuer?: string;
  subject?: string;
  // The user name and the groups by which spaces name a person among their members.
  user?: string;
  groups?: string[];
  // True for administrators, who may do everything.
  admin: boolean;
  // The caller's roles, by the names of the spaces in which it has one.
  roles?: Record<string, Role>;
  // The name of the personal token that the caller has, if it has one, and when that
  // or the caller's key ends, if it does.
  token?: string;
  expires_at?: string;
  // Whether a turn of theirs has not ended, or background work goes on.
  working?: boolean;
}

// What a member of a space may do there. Each may do what the ones before may.
export const roles = ["user", "editor", "owner"] as const;
export type Role = (typeof roles)[number];

// The kinds of what a space holds, each with that of the Kubernetes resources
// that can declare one. No resource declares a key, but a Space can have none made.
export const kinds = {
  members: "Member",
  secret_stores: "SecretStore",
  model_providers: "ModelProvider",
  mcp_servers: "MCPServer",
  sandboxes: "Sandbox",
  agents: "Agent",
  keys: "Key",
} as const;
export type Kind = keyof typeof kinds;

export interface Space {
  name: string;
  created_at: string;
  // Whether a Space resource declares the space, which is then changed and
  // deleted only there.
  declared?: boolean;
  // The kinds that people change by hand. Only resources change the others.
  editable: Kind[];
  // The caller's role in the space. An administrator may have none.
  role?: Role;
  // Who owns the space, to ask for what the caller may not do.
  owners?: Who[];
}

// What a space holds of any kind, with a name of its own there.
interface Registered {
  name: string;
  // Whether a resource declares it, which is then changed only there.
  declared?: boolean;
  created_at: string;
  updated_at: string;
}

// A user or a group, as spaces name them for members.
export interface Who {
  user?: string;
  group?: string;
  // Who the user is, once they signed in.
  person?: Principal;
}

// A role, and the name of the member by which a space gives it.
export interface Grant {
  role: Role;
  by: string;
}

// A person or a service with a role in a space, or a group whose people have the role.
export interface Member extends Who {
  role: Role;
  // The greatest role that the space gives the user besides. Only a member that is read
  // alone tells it.
  also?: Grant;
  // Those of a group who have signed in.
  people?: People;
  // When the user, or someone of the group, was active last.
  active_at?: string;
  // Whether a resource declares the member, who is then changed only there.
  declared?: boolean;
  // Who added the member by hand.
  added_by?: Principal;
  created_at: string;
  updated_at: string;
}

// person is whom the user name is for, who the server refuses to take someone else for.
export type MemberDraft = Pick<Member, "user" | "group" | "role" | "person">;

// Some people: how many they are, and a few of those who were active last.
export interface People {
  count: number;
  latest: Principal[];
}

// The members of a space, and the people with each role. Everyone counts once there,
// by the greatest role that they have.
export interface Members {
  members: Member[];
  roles: Record<Role, People>;
}

// A user or a group whom a space can have for a member.
export interface Candidate extends Who, Partial<Grant> {
  // How many of a group have signed in.
  people?: number;
}

// What is told of the secret of a key or of a token: how it begins, when it ends, if
// it does, and when it was used last, if ever.
export interface SecretInfo {
  begins: string;
  expires_at?: string;
  used_at?: string;
}

// A key of a space, with which a program calls the API as the key itself. Only the
// answer that makes or rotates it has the secret.
export interface Key extends SecretInfo {
  id: string;
  space: string;
  name: string;
  role: Exclude<Role, "owner">;
  // The only agents that it may use, if not all.
  agents?: string[];
  // How many of its sessions can be at work at once, if not as many as a person's.
  max_active_sessions?: number;
  secret?: string;
  // The secrets from before it was rotated, which still work for a while.
  replaced?: SecretInfo[];
  // Who made it.
  created_by?: Principal;
  created_at: string;
  updated_at: string;
}

export type KeyDraft = Pick<
  Key,
  "name" | "role" | "agents" | "max_active_sessions" | "expires_at"
>;

// Another secret for a key: when it ends, if it does, and whether those before it end
// at once.
export interface Rotation {
  expires_at?: string;
  end_now?: boolean;
}

// The keys of a space, or a page of those of all, and how many sessions of one can be
// at work at once that does not say so itself, if there is a limit.
export interface Keys {
  keys: Key[];
  max_active_sessions?: number;
  more?: boolean;
}

// A personal token, with which the scripts of a person call the API as them. Its role is
// the most that it lets them do in each space, and "admin" lets an administrator do
// everything.
export interface Token extends SecretInfo {
  id: string;
  name: string;
  role: Role | "admin";
  secret?: string;
  // Of everyone's: whose it is, and whether it does not work since they signed in too
  // long ago.
  person?: Principal;
  paused?: boolean;
  created_at: string;
}

export type TokenDraft = Pick<Token, "name" | "role" | "expires_at">;

// The caller's tokens, or a page of everyone's. unavailable tells why the caller can make
// none.
export interface Tokens {
  tokens: Token[];
  unavailable?: string;
  more?: boolean;
}

// Who changed what, or did what in the session of another. by is who, and what they
// called with if it has a name, or else resource is what declares the change.
export interface AuditEntry {
  id: string;
  at: string;
  // Empty for a personal token, which is in none.
  space: string;
  by?: Principal;
  credential?: string;
  resource?: string;
  action: "create" | "update" | "delete" | "stop" | "end" | "answer";
  // What it was done to: a kind, and its name, or the ID of a session.
  kind: string;
  name: string;
  // The fields that changed, as they were and as they are.
  before?: Record<string, unknown>;
  after?: Record<string, unknown>;
  // Of a session, whose it was, and with which agent.
  owner?: Principal;
  agent?: string;
}

export interface Audit {
  entries: AuditEntry[];
  more?: boolean;
}

// What of the audit log to list: the kinds, and the name of one or the text, that narrow
// it, and the entry after which a page begins.
export interface AuditPage {
  kinds?: string[];
  name?: string;
  sought?: string;
  before?: string;
}

// The name of a member, whose first part tells what it is: groups/leads is the group
// leads.
export const memberName = ({ user, group }: Who): string =>
  group ? `groups/${group}` : `users/${user}`;

// A secret store of a space, whose keys the values of the space's providers
// and MCP servers can name: where the server is, the mount of its secrets
// engine, and the path of the secret. Of its token it tells only that there is one,
// or the Kubernetes Secret that has it.
export interface SecretStore extends Registered {
  vault: { address: string; mount: string; path: string; token?: Value };
}

export type SecretStoreDraft = Pick<SecretStore, "name" | "vault">;

// The spaces that the caller sees, in the order of their names.
export interface Spaces {
  spaces: Space[];
  // Whether the caller may create spaces, and delete those that no Space
  // resource declares.
  editable?: boolean;
}

// The value of a key or of a header: in plain text, a secret that is
// stored and not shown again, or a key of a secret store of the space. A
// request gives a secret its value to store it. What a resource declares can
// name a key of a Kubernetes Secret, which no request gives.
export type Value =
  | { value: string }
  | { secret: { stored: true } | { value: string } }
  | { store_ref: { name: string; key: string } }
  | { secret_ref: { name: string; key: string } };

// A header that every request to an endpoint carries.
export type Header = { name: string } & Value;

// A model provider that a space registered for its agents: an endpoint
// with its key, or with auth "user_token" one that takes the token of
// each turn's sender.
export interface Provider extends Registered {
  space: string;
  url: string;
  headers?: Header[];
  api_key?: Value;
  auth?: string;
}

// A provider as a request registers it, or replaces the one of its name.
export type ProviderDraft = Pick<
  Provider,
  "name" | "url" | "headers" | "api_key" | "auth"
>;

// What a check of an endpoint found: whether it answered, with which HTTP
// status, why it was not reached or listed nothing, what it said as it
// refused, and the models of a provider or the tools of an MCP server that
// it listed.
export interface Check {
  reached: boolean;
  status?: number;
  reason?: string;
  message?: string;
  models?: string[];
  tools?: string[];
}

// What was read of the server with the version that it had then: a request
// that replaces it sends the version back, and is refused if someone has
// replaced it since.
export interface Versioned<Kind> {
  value: Kind;
  version?: string;
}

// What a check of a secret store of a space found: whether the store was
// reached, why not if it was not, and which of the keys that the space's
// providers and MCP servers name it has.
export interface StoreCheck {
  reached: boolean;
  reason?: string;
  keys?: { key: string; present: boolean }[];
}

// What a sandbox may use of its worker, in quantities as Kubernetes writes them: "2" or
// "500m" of the CPU, and "8Gi" of memory.
export interface Limits {
  cpu: string;
  memory: string;
}

// What the sandboxes of sessions are made of: an image that has a harness, at an address
// with its digest, and a size. The installation has the built-in ones for every space.
export interface Sandbox extends Omit<Registered, "created_at" | "updated_at"> {
  space: string;
  builtin?: boolean;
  image: string;
  resources: { limits: Limits };
  // When the space defined it, and changed it last.
  created_at?: string;
  updated_at?: string;
}

export type SandboxDraft = Pick<Sandbox, "name" | "image" | "resources">;

// A sandbox of a space, by its name, and the size that a session has of it.
export interface MadeSandbox {
  name: string;
  resources: { limits: Limits };
}

// What the sandbox of a session is made of.
export interface SessionSandbox {
  // The size that the session has of its own. A limit that it leaves out is that of the
  // sandbox that its agent names.
  resources: { limits: Partial<Limits> };
  // What it is made of, if the session has one, and when it booted so, if it has.
  current?: MadeSandbox;
  booted_at?: string;
  // What it is made of once it restarts, or wakes with nothing in its memory that has to go
  // on, unless the space has none of the name that the agent gives.
  next?: MadeSandbox;
}

// An agent: a model with instructions and MCP servers, and the sandbox that its sessions
// run in.
export interface Agent extends Registered {
  space: string;
  // What people call it, if not by its name.
  display_name?: string;
  description?: string;
  // The name of the sandbox that its sessions run in.
  sandbox: string;
  instructions?: string;
  // The model's provider, and the provider's name for the model.
  provider: string;
  model: string;
  // The names of the agent's MCP servers. The space need not have them, nor the
  // provider or the sandbox.
  mcp_servers?: string[];
  // Whether the agent draws surfaces, such as charts and forms, for the
  // clients that show them.
  a2ui?: boolean;
  // Messages with which a person may begin.
  examples?: string[];
  // What it is drawn as, if one was picked.
  look?: string;
}

// What people call the agent.
export const displayName = ({ display_name, name }: Agent) =>
  display_name || name;

// The path of an agent of a space, below /v1 for the API and below /a2a for the
// A2A protocol. A session has both names.
export const agentPath = ({ space, agent }: { space: string; agent: string }) =>
  `/spaces/${encodeURIComponent(space)}/agents/${encodeURIComponent(agent)}`;

// An agent as a request registers it, or replaces the one of its name.
export type AgentDraft = Pick<
  Agent,
  | "name"
  | "display_name"
  | "description"
  | "sandbox"
  | "instructions"
  | "provider"
  | "model"
  | "mcp_servers"
  | "a2ui"
  | "examples"
  | "look"
>;

// An MCP server that a space registered for its agents: a server at a URL,
// or with the transport stdio a command that runs in the sandbox.
export interface McpServer extends Registered {
  space: string;
  transport?: string;
  url?: string;
  headers?: Header[];
  auth?: string;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
}

// An MCP server as a request registers it, or replaces the one of its name.
export type McpServerDraft = Pick<
  McpServer,
  "name" | "transport" | "url" | "headers" | "auth" | "command" | "args" | "env"
>;

// What a space holds of a kind, such as its agents, each with a name of its own.
interface Held<Kept, Draft> {
  // All of them, in the order of their names.
  list(signal?: AbortSignal): Promise<Kept[]>;
  read(name: string, signal?: AbortSignal): Promise<Versioned<Kept>>;
  // The API refuses to register one of a name that the space has, and to replace
  // one that has another version than the one given.
  register(draft: Draft): Promise<Kept>;
  replace(draft: Draft, version?: string): Promise<Kept>;
  // As it refuses to replace one, it refuses to delete another version.
  delete(name: string, version?: string): Promise<void>;
}

// Those that are endpoints, which are checked by their names, and as a draft has
// them, with the secrets that the API keeps for the one of its name.
interface Endpoints<Kept, Draft, Found = Check> extends Held<Kept, Draft> {
  check(name: string, signal?: AbortSignal): Promise<Found>;
  checkDraft(draft: Draft): Promise<Found>;
}

// The tokens that a harness reported, as it counts them.
export interface Usage {
  total_tokens?: number;
  input_tokens?: number;
  output_tokens?: number;
  thought_tokens?: number;
  cached_read_tokens?: number;
  cached_write_tokens?: number;
}

// The tokens that were new to the model: all but those that it read again
// from its cache, which are most of what a long conversation takes.
export function fresh(usage?: Usage): number | undefined {
  if (usage?.total_tokens === undefined) return undefined;
  return Math.max(usage.total_tokens - (usage.cached_read_tokens ?? 0), 0);
}

// What a list in the order places a session by, beside its ID.
const placed: Record<SessionOrder, (of: Session) => string | number> = {
  active: ({ active_at }) => active_at,
  inactive: ({ active_at }) => active_at,
  waiting: ({ waiting_since }) => waiting_since!,
  tokens: ({ usage }) =>
    (usage?.total_tokens ?? 0) - (usage?.cached_read_tokens ?? 0),
};

// What all of them took together, if that is known of each.
export function together(all: readonly (Usage | undefined)[]) {
  const sum: Usage = {};
  for (const usage of all) {
    if (usage?.total_tokens === undefined) return undefined;
    for (const [kind, tokens] of Object.entries(usage) as [
      keyof Usage,
      number,
    ][]) {
      sum[kind] = (sum[kind] ?? 0) + tokens;
    }
  }
  return sum;
}

// How an open session is, one of these at a time. In the background only
// work beside its turns goes on.
export type SessionStatus =
  "waiting" | "running" | "queued" | "failed" | "background" | "idle";

// One strip of recent sessions uses only this small part of each session.
export interface SessionSummary {
  id: string;
  agent: string;
  title: string;
  active_at: string;
  status: SessionStatus | "ended" | "unknown";
  needs_response: boolean;
}

// What was asked of agents in some time, and what it took, as far as that is
// known.
export interface Asked {
  requests: number;
  distinct_sessions: number;
  failed_requests: number;
  usage?: Usage;
}

// A whole period of it.
export interface SessionPeriod extends Asked {
  ended_sessions: number;
  waiting_requests: number;
  reported_requests: number;
}

// How the sessions are now.
export interface SessionCounts {
  open: number;
  waiting: number;
  needs_response: number;
  running: number;
  queued: number;
  failed: number;
  background: number;
  idle: number;
  last_active_at?: string;
}

export interface SessionStats {
  observed_at: string;
  total: SessionCounts;
  agents: ({ agent: string } & SessionCounts)[];
}

// How long a part of a period is.
export type Bucket = "1m" | "15m" | "1h" | "1d" | "1w";

// What was asked in a period, of all together, part by part, and of each.
export interface UsageStats {
  since: string;
  until: string;
  total: { period: SessionPeriod };
  buckets: ({ start: string } & Asked)[];
  agents: { agent: string; period: SessionPeriod }[];
}

// Which sessions a list has first: those that were active last, or those that
// were not for the longest, those that have waited longest for an answer, of
// those that wait alone, or those that took the most tokens.
export type SessionOrder = "active" | "inactive" | "waiting" | "tokens";

export interface SessionFilters {
  q?: string;
  status?: readonly SessionStatus[];
  // Only those that wait for the caller's answer.
  needsResponse?: boolean;
  // Only those that agents opened, or only those that none did.
  called?: boolean;
  // Those that were active last are first unless it says otherwise.
  order?: SessionOrder;
}

// A session: a conversation with an agent, in a sandbox of its own.
export interface Session {
  id: string;
  // The names of its agent and of the agent's space.
  space: string;
  agent: string;
  // That of its first message, until a client gives it another.
  title: string;
  // Where it works, if that is a folder outside of its sandbox.
  folder?: string;
  created_at: string;
  // When the newest message to it came.
  active_at: string;
  // The session whose agent opened this one over A2A, if one did.
  parent_session?: string;
  owner: Principal;
  ended_at?: string;
  end_reason?: string;
  sandbox?: "awake" | "asleep" | "lost";
  // How many turns it has, but for those whose place edited messages took.
  turns?: number;
  last_turn?: TurnState;
  // The turn to answer can be older than the last message in the queue.
  waiting_turn_id?: string;
  // Since when it waits for an answer, while it does, and what it asks first.
  waiting_since?: string;
  waiting_for?: WaitingFor;
  // The names of the MCP servers that the session's next turns use: its agent's,
  // but for those that the session turned on or off for itself.
  mcp_servers?: string[];
  usage?: Usage;
  background?: Background;
}

// What a session asks, in short, which is not enough to answer it: leave to
// call a tool, with what the harness calls the call and what the agent says
// that it is for, if they were told, or an answer on a surface.
export interface WaitingFor {
  kind: "approval" | "surface";
  tool_kind?: string;
  title?: string;
  description?: string;
}

// What goes on in a session beside its turns, if anything does: how many
// commands and subagents run, how many requests for leave wait for the
// session's owner, and whether the agent writes without a message to
// reply to.
export interface Background {
  running?: number;
  waiting?: number;
  responding?: boolean;
}

export function waitingTurn(session: Session): string | undefined {
  if (session.ended_at) return;
  return (
    session.waiting_turn_id ??
    (session.last_turn?.waiting ? session.last_turn.id : undefined)
  );
}

// Whether the session waits for its owner to answer: in a turn, or in what
// goes on beside its turns.
export function waits(session: Session): boolean {
  return (
    waitingTurn(session) !== undefined ||
    (!session.ended_at && !!session.background?.waiting)
  );
}

// Whether a turn of the session is not over, which keeps it from being ended.
// Ending it is the way out of a turn whose stop nobody could confirm.
export function busy(session: Session): boolean {
  return (
    !!session.waiting_turn_id ||
    (!!session.last_turn &&
      !session.last_turn.ended_at &&
      session.last_turn.execution !== "quarantined")
  );
}

// Each wait on the same surface has its own request.
export interface SurfaceRequest {
  id: string;
  request: string;
}

// A turn of a session, without what was said and done in it.
export interface TurnState {
  id: string;
  // The turn's number in its session, from 1.
  seq: number;
  state:
    "queued" | "running" | "completed" | "failed" | "cancelled" | "expired";
  execution?:
    "not_granted" | "granted" | "unknown" | "stopping" | "quarantined";
  // Whether the turn waits for a person's answer.
  waiting?: boolean;
  surface_requests?: SurfaceRequest[];
  created_at: string;
  started_at?: string;
  ended_at?: string;
  stop_reason?: string;
  failure?: { reason: string; message?: string };
  usage?: Usage;
  // The turn whose agent sent the message over A2A, if one did.
  parent_turn?: string;
}

// What a turn in the queue waits for: an earlier turn of its session, one of
// its sender's sessions that are at work, as many as limit lets be so at
// once, or a worker with room, which one of these sessions can also make. A
// turn that has left the queue waits for nothing. Only the sender is told
// which sessions.
export interface Queued {
  waits_for?: "turn" | "sender" | "anyone" | "worker";
  limit?: number;
  sessions?: ActiveSession[];
}

// A session that is at work, by its agent and that one's space, and what keeps
// it so: a turn, what goes on beside the turns, or a terminal, a command or a
// transfer of files that a person has open.
export interface ActiveSession {
  id: string;
  space: string;
  agent: string;
  title: string;
  at: ("turn" | "background" | "workspace")[];
}

// What the agent of a session asked of another over A2A: the turn that its
// message began, and the session of that turn.
export interface Call {
  turn: TurnState;
  session: Session;
}

// A long value, of which an item or an event has only the beginning, or
// nothing: its place as a JSON Pointer, the text that has the whole of it, and
// how many bytes of that text are of the value.
export interface Body {
  at: string;
  body: string;
  end: number;
  sha256?: string;
  // The text follows what is at the place, as the head of a data URL.
  appends?: boolean;
  // The text is the JSON of the value.
  json?: boolean;
}

// A long value of a turn's item, by its number from 1. The turn itself, with
// its message and why it failed, is 0.
export interface Excerpt extends Body {
  turn_id: string;
  item: number;
  // Whether a message has files that its beginning does not tell of.
  media?: boolean;
}
export interface ItemPage {
  surface_requests?: SurfaceRequest[];
  items?: Item[];
  // Where the items are in the turn, from 1 on, if they are only those that
  // changed since a revision.
  positions?: number[];
  excerpts?: Excerpt[];
  revision?: number;
  next_item?: number;
}

// A turn, with the message that began it and what the agent said and did.
export interface Turn extends TurnState, ItemPage {
  // The session of the parent turn, while it is kept.
  parent_session?: string;
  sender?: Principal;
  // Who stopped a turn that was cancelled, if anyone did.
  cancelled_by?: Principal;
  message: Message;
  // The first of the turns whose place an edited message took, all until its
  // own.
  replaces?: number;
  // Whether an edited message can take the place of the turn's.
  replaceable?: boolean;
  waiting_item?: number;
  last_message_item?: number;
  // Whether the saved history has a gap.
  incomplete?: boolean;
  // When the server learned that the agent remembers the turn no longer,
  // as when its sandbox was lost: all of it, or what came after the
  // request of its harness with this ID.
  forgotten_at?: string;
  forgotten_after?: string;
  // The last responses that the agent began by itself after the turn, in
  // order, and whether there are more before them.
  follow_ups?: Work[];
  earlier_follow_ups?: boolean;
}

// What an agent does beside the turns of its session: a command that runs
// in the background, an agent that it gave a task, or a response that it
// began without a message to reply to. It goes on as the turn that started
// it ends.
export interface Work {
  id: string;
  kind: "terminal" | "subagent" | "response";
  // The command, or what the harness calls a subagent, and what else it
  // says of the subagent. Both are cut short.
  title?: string;
  description?: string;
  // A subagent waits for an answer. The harness does not say how work is
  // that is unknown, or it was lost with its sandbox if it has ended.
  state: "running" | "waiting" | "ended" | "unknown";
  stop_reason?: string;
  // The turn that started the work, if it is known, or that a response
  // follows.
  turn_id?: string;
  turn_seq?: number;
  subagent_id?: string;
  // What names a command in the content of the call that ran it.
  terminal_id?: string;
  started_at: string;
  ended_at?: string;
  // Whether the harness can stop this work alone.
  cancellable?: boolean;
  // Whether a response goes on with the turn that it follows, whose own work
  // ended right before it, and what it took, once it has ended.
  continues?: boolean;
  usage?: Usage;
  // The last request to stop it. The harness has until confirm_by to end
  // the work, which can be asked for again after that.
  cancel?: { at: string; by?: Principal; confirm_by: string };
  // The last events of a response, in the list of turns, where that has room
  // for them.
  events?: WorkEvents;
}

// An event of work, as those of a turn are, and the long values that its data
// has not.
export interface WorkEvent {
  seq: number;
  type: string;
  at: string;
  data: Record<string, unknown>;
  bodies?: Body[];
}

// Events of work, in order, the positions that they cover, and whether
// there are more in the direction in which they were read.
export interface WorkEvents {
  events: WorkEvent[];
  first?: number;
  last?: number;
  more?: boolean;
}

// A request for a person's leave that no turn waits for: the work that
// asks, if the harness says, the answer that the owner gave, which the
// harness has until confirm_by to take, and the outcome once it is closed.
export interface WorkApproval extends Pick<
  Approval,
  "id" | "tool_call" | "options" | "option_id"
> {
  work_id?: string;
  bodies?: Body[];
  asked_at: string;
  answered_at?: string;
  confirm_by?: string;
  outcome?: "selected" | "cancelled" | "unknown";
}

// The commands and subagents of a session, those that go on oldest first or
// those that have ended last first, and its open requests, oldest first.
// tracked tells whether the harness reports what it runs in the background,
// once a turn has started. A session's stream adds the response that the
// agent writes or, if it writes none, the last one after the newest turn.
export interface SessionWork {
  work: Work[];
  // How many have ended, in the list of those.
  total?: number;
  approvals: WorkApproval[];
  tracked?: boolean;
  response?: Work;
}

// A message, as A2A has it: with what its extensions say in its metadata,
// and the tasks that it refers to, such as the one whose surface it acts on.
export interface Message {
  messageId: string;
  role: "ROLE_USER" | "ROLE_AGENT";
  parts: Part[];
  metadata?: Record<string, unknown>;
  referenceTaskIds?: string[];
}

// A part of a message: a text, or a file by its bytes or its address, or
// data.
export interface Part {
  text?: string;
  raw?: string;
  url?: string;
  data?: unknown;
  filename?: string;
  mediaType?: string;
}

// A file that was uploaded for a message to an agent to name, by its url.
export interface Uploaded {
  id: string;
  url: string;
  name: string;
  media_type?: string;
  size: number;
  created_at: string;
}

// What was read of a file: its bytes, or the first of them, and how large
// the whole file is, unless the API's answer did not show it.
export interface Read {
  bytes: Blob;
  size?: number;
}

// An entry of a session's workspace, the directory of its sandbox where
// its agent works: a file, a directory, or something else. A link has the
// type of what it names, or symlink if that is missing or outside the
// workspace, and the path that it names in target. A file has its size,
// in bytes, and its version, which changes when the file does. What a
// search found has its path in the workspace.
export interface Entry {
  name: string;
  type: "file" | "directory" | "other" | "symlink";
  size?: number;
  modified_at: string;
  version?: string;
  target?: string;
  path?: string;
}

// A page of a directory of a workspace: its directories first, and each
// kind by name. next goes on to the entries after it, if there are any.
export interface Listed {
  entries: Entry[];
  next?: string;
}

// What a write requires of the file that is at its path: that it has the
// version still, or that there is none.
export interface Unless {
  version?: string;
  absent?: boolean;
}

// How full the context of a session's harness is: the tokens in it, of the
// size of the model's window, if the harness tells that.
export interface Context {
  used: number;
  size?: number;
}

// How much of the CPU and memory of a session's sandbox was in use at a time, of what
// the sandbox had: CPUs, of which 0.5 is half of one, and bytes of memory.
export interface Resources {
  cpu: { used: number; limit: number };
  memory: { used: number; limit: number };
  at: string;
}

// What the server tells of a session that is followed: the session as it
// is and as it changes, a turn that was queued, by its task, with its
// number in the session and who sent it, how full the context of the
// session's harness is, how much of the CPU and memory of its sandbox is in
// use while a turn runs, and how the session's sandbox is readied for a
// turn: it starts or wakes, and then it is ready, or the turn has ended
// before. Of what goes on beside the turns it tells all as a stream begins,
// then each work and each request as it changes, and that work has more
// events. id is the event's, from which a later stream goes on.
export type SessionEvent = { id?: string } & (
  | { type: "session"; session: Session }
  | {
      type: "task";
      task: string;
      seq: number;
      replaces?: number;
      sender: Principal;
    }
  | { type: "context"; context: Context }
  // The title that the harness gives the conversation, which the session
  // does not have by that.
  | { type: "title"; title: string }
  | { type: "resources"; resources: Resources }
  | { type: "background"; background: SessionWork }
  | { type: "work"; work: Work }
  | { type: "approval"; approval: WorkApproval }
  | { type: "output" }
  | {
      type: "sandbox";
      task: string;
      state: "starting" | "waking" | "ready" | "ended";
    }
);

// What an agent said, thought or did in a turn: what it said or thought
// is a text, or pieces of content that are not text. A turn has other
// kinds of items too, which have a type of their own.
export type Item =
  | { type: "message" | "thought"; text?: string; content?: Block[] }
  | Unsupported
  | ToolCall
  | Plan
  | Approval
  | SurfaceItem
  | AnswerItem
  | SubagentItem
  | { type: "mcp_unsupported" };

// Where the agent gave work to a subagent of its harness, which the
// session's background work has by the ID.
export interface SubagentItem {
  type: "subagent";
  id: string;
}

// A surface that the agent drew, as A2UI messages in order, and whether the
// agent waited on it for a person's answer.
export interface SurfaceItem {
  type: "surface";
  id: string;
  messages: Record<string, unknown>[];
  asked?: boolean;
}

// A person's answer on a surface on which the agent waited: what they said,
// and the button that they pressed, if they pressed one.
export interface AnswerItem {
  type: "answer";
  surface: string;
  request?: string;
  text?: string;
  // It is null where the button sent more than an item has.
  action?: { name: string; context?: Record<string, unknown> } | null;
  answered_by?: Principal;
}

// The MCP servers of the agent that its harness cannot use, as their
// transport is not one that it has: the turn runs without them.
export interface Unsupported {
  type: "mcp_unsupported";
  servers?: { name: string; transport?: string }[];
}

// A request of the agent's harness for a person's leave to call a tool,
// by its ID in its turn: the call, and the answers that the harness
// takes. Once someone has answered it has who did, and once the harness
// has the answer, or the turn stopped before one came, the outcome.
export interface Approval {
  type: "approval";
  id: string;
  tool_call?: Omit<ToolCall, "type">;
  options?: ApprovalOption[];
  waiting?: boolean;
  answer?: Message;
  answered_by?: Principal;
  outcome?: "selected" | "cancelled";
  // The option that was chosen.
  option_id?: string;
}

export interface ApprovalOption {
  id: string;
  name?: string;
  // allow_once, allow_always, reject_once, or reject_always.
  kind?: string;
}

// The plan that the agent made for a turn, as it was last: what it means
// to do, in order, and how far each is.
export interface Plan {
  type: "plan";
  entries?: PlanEntry[];
}

export interface PlanEntry {
  content: string;
  status?: "pending" | "in_progress" | "completed";
}

// A call of a tool, as the agent's harness tells it. Harnesses fill it
// differently: what a call is about is in its title, its input or its
// locations.
export interface ToolCall {
  type: "tool_call";
  id: string;
  title?: string;
  // What the tool does: read, edit, delete, move, search, execute, think,
  // fetch, or other.
  kind?: string;
  // pending, in_progress, completed, or failed.
  status?: string;
  // What the tool was given.
  input?: unknown;
  output?: unknown;
  // What the call shows: texts, and the changes of files.
  content?: ToolContent[];
  // The files that the call is about.
  locations?: { path: string; line?: number }[];
  // The MCP server, by its name, and its tool, if the call is of one.
  mcp?: { server: string; tool: string };
  // When the harness told of the call first, and that it had ended.
  started_at?: string;
  ended_at?: string;
}

// A piece of content that is not text, as the agent's harness sent it: a
// picture or a sound with its bytes, in base64, what a file is named and
// where it is, or a file with its text or its bytes.
export interface Block {
  // How large the block's file is, in bytes, where the file is read, and what
  // tells it from others, if the block came without it.
  size?: number;
  url?: string;
  digest?: string;
  // image, audio, resource_link, or resource.
  type: string;
  data?: string;
  mimeType?: string;
  uri?: string;
  name?: string;
  title?: string;
  resource?: { uri?: string; mimeType?: string; text?: string; blob?: string };
}

// A piece of what a tool call shows: a text, with a path the change of a
// file, from its old text to its new one, or a piece of content that is
// not text. Other types have other fields.
export interface ToolContent extends Block {
  text?: string;
  path?: string;
  old_text?: string | null;
  new_text?: string;
  changes?: { operation: string; path: string; oldPath?: string }[];
  patch?: { format: string; text: string };
  terminal_id?: string;
}

// What the server tells as something of a space changes: a session of the
// space's agents as it is now, or what else changed, by its kind, and what
// is gone.
export type SpaceEvent =
  | { type: "session"; session: Session }
  | { type: "space" | "agent" | "model_provider" | "mcp_server" | "sandbox" }
  | { type: "deleted"; kind: "session"; id: string }
  | {
      type: "deleted";
      kind: "space" | "agent" | "model_provider" | "mcp_server" | "sandbox";
      name: string;
    };

// The title that the server gives a session from the message that opens it:
// the first line of its text, or else the name of its first file, of at most
// 200 characters, with plain spaces and without control characters.
export function titleOf({ parts }: Pick<Message, "parts">): string {
  const lines = parts.flatMap((part) => part.text?.split("\n") ?? []);
  const names = parts.flatMap((part) => part.filename ?? []);
  const plain = (line: string) =>
    line
      .trim()
      .replace(/\s/g, " ")
      .replace(/\p{Cc}/gu, "");
  const line = [...lines, ...names].find(plain) ?? "";
  return [...plain(line)].slice(0, 200).join("");
}

// How many a page of each list has, and the list of an agent's newest
// sessions. A page with fewer is the last.
export const pageSize = {
  sessions: 50,
  turns: 20,
  recent: 5,
  calls: 50,
  entries: 200,
  work: 50,
  found: 50,
};

// What a person wrote to find something by. Of a key or a token, whatever it was copied
// with, that is only how it begins: addresses are written to logs.
export const findable = (sought: string) =>
  /av[kpm]_\w{0,4}/.exec(sought)?.[0] ?? sought.trim();

// Asks for a page of what has the text, after the one of the ID.
function foundBy(sought: string, before?: string): URLSearchParams {
  const query = new URLSearchParams({ limit: String(pageSize.found) });
  const text = findable(sought);
  if (text) query.set("q", text);
  if (before) query.set("before", before);
  return query;
}

// A request that the API refused, with the code and the message of its
// answer.
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

export class Api {
  readonly #base: string;
  readonly #fetch: Fetch;
  // The API sends only a few files at once to a person.
  readonly #few = limited(4);

  // The API is at base, and send is how requests reach it.
  constructor(base: string, send: Fetch) {
    this.#base = base;
    this.#fetch = send;
  }

  // Answered without a token.
  auth(signal?: AbortSignal): Promise<Auth> {
    return this.#get("/v1/auth", signal);
  }

  me(signal?: AbortSignal): Promise<Me> {
    return this.#get("/v1/me", signal);
  }

  spaces(signal?: AbortSignal): Promise<Spaces> {
    return this.#get("/v1/spaces", signal);
  }

  // Creates a space, unless there is one of the name.
  createSpace(name: string): Promise<Space> {
    const path = `/v1/spaces/${encodeURIComponent(name)}`;
    return this.#send("PUT", path, { unless: true });
  }

  // Deletes the space with all that it holds.
  deleteSpace(name: string): Promise<void> {
    return this.#send("DELETE", `/v1/spaces/${encodeURIComponent(name)}`);
  }

  // What a space holds. Deleting an agent stops its turns and ends its sessions.
  members(space: string) {
    const of = `/v1/spaces/${encodeURIComponent(space)}`;
    // Only the first slash of a name parts it.
    const at = (name: string) =>
      name
        .split(/\/(.*)/s, 2)
        .map(encodeURIComponent)
        .join("/");
    return {
      ...this.#held<Member, MemberDraft, never>(
        space,
        "members",
        memberName,
        at,
      ),
      list: (signal?: AbortSignal): Promise<Members> =>
        this.#get(`${of}/members`, signal),
      // Whom the space can have, among those who have signed in and their groups, by
      // a part of their names.
      find: async (sought: string, signal?: AbortSignal) => {
        const { candidates } = await this.#get<{ candidates: Candidate[] }>(
          `${of}/candidates?q=${encodeURIComponent(sought)}`,
          signal,
        );
        return candidates;
      },
    };
  }
  keys(space: string) {
    const of = `/v1/spaces/${encodeURIComponent(space)}/keys`;
    return {
      ...this.#held<Key, KeyDraft, never>(space, "keys"),
      list: (signal?: AbortSignal): Promise<Keys> => this.#get(of, signal),
      rotate: (name: string, body: Rotation, version?: string): Promise<Key> =>
        this.#send("POST", `${of}/${encodeURIComponent(name)}/rotate`, {
          body,
          version,
        }),
    };
  }
  secretStores(
    space: string,
  ): Omit<Endpoints<SecretStore, SecretStoreDraft, StoreCheck>, "checkDraft"> {
    return this.#held(space, "secret-stores");
  }
  agents(space: string): Held<Agent, AgentDraft> {
    return this.#held(space, "agents");
  }
  providers(space: string): Endpoints<Provider, ProviderDraft> {
    return this.#held(space, "model-providers");
  }
  mcpServers(space: string): Endpoints<McpServer, McpServerDraft> {
    return this.#held(space, "mcp-servers");
  }
  sandboxes(space: string): Held<Sandbox, SandboxDraft> {
    return this.#held(space, "sandboxes");
  }

  // What a space holds of the kind, of which nameOf tells the name of a draft, and at
  // the path of a name.
  #held<Kept, Draft extends object, Found>(
    space: string,
    kind: string,
    nameOf = (draft: Draft) => (draft as { name: string }).name,
    at: (name: string) => string = encodeURIComponent,
  ): Endpoints<Kept, Draft, Found> {
    const all = `/v1/spaces/${encodeURIComponent(space)}/${kind}`;
    const one = (name: string) => `${all}/${at(name)}`;
    return {
      list: async (signal) => {
        const answer = await this.#get<Record<string, Kept[]>>(all, signal);
        return answer[kind.replaceAll("-", "_")] ?? [];
      },
      read: (name, signal) => this.#read(one(name), signal),
      register: (body) =>
        this.#send("PUT", one(nameOf(body)), { body, unless: true }),
      replace: (body, version) =>
        this.#send("PUT", one(nameOf(body)), { body, version }),
      delete: (name, version) => this.#send("DELETE", one(name), { version }),
      check: (name, signal) =>
        this.#send("POST", `${one(name)}/check`, { signal }),
      checkDraft: (body) => this.#send("POST", `${all}/check`, { body }),
    };
  }

  // The personal tokens of the caller.
  tokens(signal?: AbortSignal): Promise<Tokens> {
    return this.#get("/v1/me/tokens", signal);
  }
  makeToken(body: TokenDraft): Promise<Token> {
    return this.#send("POST", "/v1/me/tokens", { body });
  }
  revokeToken(name: string): Promise<void> {
    return this.#send("DELETE", `/v1/me/tokens/${encodeURIComponent(name)}`);
  }

  // The keys of all spaces, and the personal tokens of everyone, for administrators,
  // the newest first, a page at a time: those that have the text in their names, or
  // begin with it.
  allKeys(sought: string, before?: string, signal?: AbortSignal) {
    return this.#get<Keys>(`/v1/keys?${foundBy(sought, before)}`, signal);
  }
  allTokens(sought: string, before?: string, signal?: AbortSignal) {
    return this.#get<Tokens>(`/v1/tokens?${foundBy(sought, before)}`, signal);
  }
  revokeAnyToken(id: string): Promise<void> {
    return this.#send("DELETE", `/v1/tokens/${encodeURIComponent(id)}`);
  }

  // Who changed what in a space, or in all without one, the newest first.
  audit(
    space: string | undefined,
    { kinds = [], name, sought, before }: AuditPage,
    signal?: AbortSignal,
  ): Promise<Audit> {
    const query = foundBy(sought ?? "", before);
    for (const kind of kinds) query.append("kind", kind);
    if (name) query.set("name", name);
    const at = space ? `/spaces/${encodeURIComponent(space)}` : "";
    return this.#get(`/v1${at}/audit?${query}`, signal);
  }

  // The address at which the agent of the path is called over A2A.
  agentAddress(agent: string): string {
    return `${this.#base}/a2a${agent}`;
  }

  // How the sessions of the space and of each of its agents are now.
  sessionStats(space: string, signal?: AbortSignal) {
    return this.#get<SessionStats>(
      `/v1/spaces/${encodeURIComponent(space)}/sessions/stats`,
      signal,
    );
  }

  // What was asked of the space's agents, or of one, since a time until
  // another, or until now, in parts that begin by the clock of this device.
  usage(
    space: string,
    within: { since: string; until?: string; bucket: Bucket },
    agent?: string,
    signal?: AbortSignal,
  ) {
    const query = new URLSearchParams({
      ...within,
      time_zone: Intl.DateTimeFormat().resolvedOptions().timeZone,
      ...(agent && { agent }),
    });
    return this.#get<UsageStats>(
      `/v1/spaces/${encodeURIComponent(space)}/sessions/stats?${query}`,
      signal,
    );
  }

  async recentSessions(
    space: string,
    signal?: AbortSignal,
  ): Promise<SessionSummary[]> {
    const result = await this.#get<{ sessions: SessionSummary[] }>(
      `/v1/spaces/${encodeURIComponent(space)}/sessions/recent?limit=20`,
      signal,
    );
    return result.sessions;
  }

  // How many open sessions in this scope are in each state, and how many of
  // them the caller can answer.
  async sessionCounts(
    space: string,
    mine: boolean,
    agents: readonly string[],
    signal?: AbortSignal,
  ): Promise<SessionCounts> {
    const query = new URLSearchParams();
    if (mine) query.set("mine", "true");
    for (const agent of agents) query.append("agent", agent);
    const stats = await this.#get<{ total: SessionCounts }>(
      `/v1/spaces/${encodeURIComponent(space)}/sessions/stats${query.size ? "?" + query : ""}`,
      signal,
    );
    return stats.total;
  }

  // A page of the sessions of the space's agents: those after the one that
  // the page before ended with, only the caller's own with mine, with agents
  // only those of the agents of those names, and with ended only those that
  // have ended, or only those that have not.
  async sessions(
    space: string,
    page: SessionFilters & {
      before?: Session;
      mine?: boolean;
      agents?: readonly string[];
      ended?: boolean;
    } = {},
    signal?: AbortSignal,
  ): Promise<Session[]> {
    const { order = "active" } = page;
    const query = new URLSearchParams({
      order,
      limit: String(pageSize.sessions),
    });
    if (page.mine) query.set("mine", "true");
    if (page.ended !== undefined) query.set("ended", String(page.ended));
    if (page.called !== undefined) query.set("called", String(page.called));
    for (const agent of page.agents ?? []) query.append("agent", agent);
    if (page.q) query.set("q", page.q);
    for (const status of page.status ?? []) query.append("status", status);
    if (page.needsResponse) query.set("needs_response", "true");
    if (page.before)
      query.set("before", `${placed[order](page.before)},${page.before.id}`);
    const listed = await this.#get<{ sessions: Session[] }>(
      `/v1/spaces/${encodeURIComponent(space)}/sessions?${query}`,
      signal,
    );
    return listed.sessions;
  }

  session(id: string, signal?: AbortSignal): Promise<Session> {
    return this.#get(`/v1/sessions/${encodeURIComponent(id)}`, signal);
  }

  // Those of the sessions that are in the space, by their IDs, of which a
  // request takes at most 100.
  async sessionsNamed(
    space: string,
    ids: readonly string[],
  ): Promise<Session[]> {
    const query = new URLSearchParams(ids.map((id) => ["id", id]));
    const listed = await this.#get<{ sessions: Session[] }>(
      `/v1/spaces/${encodeURIComponent(space)}/sessions?${query}`,
    );
    return listed.sessions;
  }

  // The few sessions of the agent of the path that got a message last, of those
  // that have not ended and no agent opened: only the caller's own with mine.
  async recent(
    agent: string,
    mine: boolean,
    signal?: AbortSignal,
  ): Promise<Session[]> {
    const query = new URLSearchParams({
      order: "active",
      limit: String(pageSize.recent),
      ended: "false",
      called: "false",
    });
    if (mine) query.set("mine", "true");
    const listed = await this.#get<{ sessions: Session[] }>(
      `/v1${agent}/sessions?${query}`,
      signal,
    );
    return listed.sessions;
  }

  // A page of the session's turns, newest first: the turns before the one
  // with the number before.
  async turns(
    session: string,
    before?: number,
    signal?: AbortSignal,
  ): Promise<Turn[]> {
    const query = new URLSearchParams({ limit: String(pageSize.turns) });
    if (before !== undefined) query.set("before", String(before));
    const listed = await this.#get<{ turns: Turn[] }>(
      `/v1/sessions/${encodeURIComponent(session)}/turns?${query}`,
      signal,
    );
    return listed.turns.map((turn) =>
      addressed(turn, turnPath(session, turn.id)),
    );
  }

  // A page of what the session's agent asked of others, newest first: what
  // began before the turn with the ID.
  async calls(session: string, before?: string, signal?: AbortSignal) {
    const query = new URLSearchParams({ limit: String(pageSize.calls) });
    if (before !== undefined) query.set("before", before);
    const listed = await this.#get<{ calls: Call[] }>(
      `/v1/sessions/${encodeURIComponent(session)}/calls?${query}`,
      signal,
    );
    return listed.calls;
  }

  // One turn of the session, which may be far before those that were read.
  async turn(session: string, id: string, signal?: AbortSignal) {
    const page = await this.#get<{ turns: Turn[] }>(
      `/v1/sessions/${encodeURIComponent(session)}/turns?turn=${encodeURIComponent(id)}`,
      signal,
    );
    const turn = page.turns.find((turn) => turn.id === id);
    return turn ? addressed(turn, turnPath(session, id)) : null;
  }

  // What the turn waits for in the queue, as this moment has it.
  queued(session: string, id: string, signal?: AbortSignal): Promise<Queued> {
    return this.#get(`${turnPath(session, id)}/queue`, signal);
  }

  // A page of the turn's items as they are now: those after the first so
  // many, and of them, with since, only those that changed since that
  // revision.
  async items(
    session: string,
    id: string,
    { after = 0, since }: { after?: number; since?: number },
    signal?: AbortSignal,
  ): Promise<ItemPage> {
    const query = new URLSearchParams();
    if (after) query.set("after", String(after));
    if (since) query.set("since", String(since));
    const base = turnPath(session, id);
    const page = await this.#get<ItemPage>(`${base}/items?${query}`, signal);
    if (page.next_item !== undefined && page.next_item <= after)
      throw new Error("The server repeats a page of the turn.");
    return addressed(page, base, after);
  }

  // The text of a long value of what is at the base, a turn, a work or a
  // request, or the rest of it from a byte on.
  body(
    base: string,
    ref: Body,
    start = 0,
    signal?: AbortSignal,
  ): Promise<string> {
    return this.#file(async () => {
      const response = await this.#ask(bodyPath(base, ref), {
        signal,
        headers: start > 0 ? { Range: `bytes=${start}-` } : undefined,
      });
      const range = `bytes ${start}-${ref.end - 1}/${ref.end}`;
      if (
        start > 0
          ? response.status !== 206 ||
            response.headers.get("content-range") !== range
          : response.status !== 200
      )
        throw new Error("Unexpected range of the value.");
      const bytes = await response.arrayBuffer();
      if (bytes.byteLength !== ref.end - start)
        throw new Error("The whole value could not be read.");
      return new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(
        bytes,
      );
    });
  }

  // The commands and subagents that go on in the session, and its open
  // requests.
  work(session: string, signal?: AbortSignal): Promise<SessionWork> {
    return this.#get(
      `/v1/sessions/${encodeURIComponent(session)}/work`,
      signal,
    );
  }

  // Those that have ended, the last first, or those that ended before the
  // one with the ID.
  endedWork(
    session: string,
    before?: string,
    signal?: AbortSignal,
  ): Promise<SessionWork> {
    const query = new URLSearchParams({
      ended: "true",
      limit: String(pageSize.work),
    });
    if (before) query.set("before", before);
    return this.#get(
      `/v1/sessions/${encodeURIComponent(session)}/work?${query}`,
      signal,
    );
  }

  // The last events of the work, those before a position, or the first after
  // one.
  workEvents(
    session: string,
    work: string,
    from: { before?: number; after?: number } = {},
    signal?: AbortSignal,
  ): Promise<WorkEvents> {
    const query = new URLSearchParams();
    if (from.before !== undefined) query.set("before", String(from.before));
    if (from.after !== undefined) query.set("after", String(from.after));
    return this.#get(
      `${workOf(session, work)}/events${query.size ? "?" + query : ""}`,
      signal,
    );
  }

  // Asks the harness to stop the work alone. The work has ended only once
  // the session's stream tells so.
  cancelWork(session: string, work: string): Promise<Work> {
    return this.#send("POST", `${workOf(session, work)}/cancel`);
  }

  // Answers a request that no turn waits for with one of its options.
  answerApproval(
    session: string,
    approval: string,
    option: string,
  ): Promise<WorkApproval> {
    return this.#send("POST", approvalPath(session, approval), {
      body: { option_id: option },
    });
  }

  // The responses that the agent began by itself after the turn, before the
  // one with the ID, and whether there are earlier ones.
  followUps(
    session: string,
    turn: string,
    before: string,
  ): Promise<{ follow_ups: Work[]; earlier?: boolean }> {
    return this.#get(
      `/v1/sessions/${encodeURIComponent(session)}/turns/${encodeURIComponent(turn)}/follow-ups?${new URLSearchParams({ before })}`,
    );
  }

  // Gives the session the title, which must not be blank.
  retitle(id: string, title: string): Promise<Session> {
    return this.#send("PUT", `/v1/sessions/${encodeURIComponent(id)}`, {
      body: { title },
    });
  }

  // Opens a session of the caller's, under the title, that goes on from the
  // turn of this one of theirs, or else from where it is. The API refuses
  // while something goes on in it.
  fork(id: string, title: string, turn?: string): Promise<Session> {
    return this.#send("POST", `/v1/sessions/${encodeURIComponent(id)}/fork`, {
      body: { title, turn },
    });
  }

  // Ends the session, which deletes its sandbox. The API refuses while a
  // turn of the session has not ended.
  end(id: string): Promise<Session> {
    return this.#send("DELETE", `/v1/sessions/${encodeURIComponent(id)}`);
  }

  // Deletes what the server keeps of a session that has ended: the session,
  // its turns and the files of its messages. It cannot be read again.
  deleteRecord(id: string): Promise<void> {
    return this.#send(
      "DELETE",
      `/v1/sessions/${encodeURIComponent(id)}/record`,
    );
  }

  // Turns an MCP server of the agent's space on or off for the session's
  // next turns, and resolves with the session.
  serve(session: string, server: string, enabled: boolean): Promise<Session> {
    return this.#send(
      "PUT",
      `/v1/sessions/${encodeURIComponent(session)}/mcp-servers/${encodeURIComponent(server)}`,
      { body: { enabled } },
    );
  }

  // Gives the session's next turns its agent's MCP servers again, and
  // resolves with the session.
  serveAgents(session: string): Promise<Session> {
    return this.#send(
      "DELETE",
      `/v1/sessions/${encodeURIComponent(session)}/mcp-servers`,
    );
  }

  // What the session's sandbox is made of, and is to be.
  sandboxOf(session: string, signal?: AbortSignal): Promise<SessionSandbox> {
    return this.#get(sandboxPath(session), signal);
  }

  // Gives the session a size of its own, which its sandbox has from the next time that it
  // restarts or wakes: the limits that are there, in place of its agent's.
  resize(session: string, limits: Partial<Limits>): Promise<SessionSandbox> {
    return this.#send("PUT", sandboxPath(session), {
      body: { resources: { limits } },
    });
  }

  // Boots the session's sandbox anew, which ends all that runs in it. The API refuses
  // while a turn of the session has not ended.
  restart(session: string): Promise<SessionSandbox> {
    return this.#send("POST", `${sandboxPath(session)}/restart`);
  }

  // Keeps the file for a message to the agent of the path to name. The API
  // refuses a file that is larger than the installation allows. While it has too
  // much to do, or the person has sent it a lot at once, the file goes again.
  async upload(
    agent: string,
    file: File,
    signal?: AbortSignal,
  ): Promise<Uploaded> {
    const query = new URLSearchParams({ name: file.name });
    for (let pause = 1000; ; pause = Math.min(2 * pause, 15_000)) {
      signal?.throwIfAborted();
      try {
        const response = await this.#ask(`/v1${agent}/files?${query}`, {
          method: "POST",
          headers: {
            accept: "application/json",
            "content-type": file.type || "application/octet-stream",
          },
          body: file,
          signal,
        });
        return (await response.json()) as Uploaded;
      } catch (error) {
        const later =
          error instanceof ApiError &&
          ["request_busy", "storage_rate"].includes(error.code);
        if (!later) throw error;
      }
      await new Promise((resolve) => setTimeout(resolve, pause));
    }
  }

  // The bytes of a file that a message or an event names by the URL, or with
  // first as many of them from its beginning, or from its end if that is
  // negative. They are read at the API's address here, whichever address the
  // URL has for it.
  read(url: string, first?: number, signal?: AbortSignal): Promise<Read> {
    const { pathname, search } = new URL(url, "http://api.invalid");
    return this.#file(() => this.#bytes(pathname + search, first, signal));
  }

  // A page of the directory at the path of the session's workspace, or of
  // the workspace itself: the entries after the one that after names, the
  // next of the page before. The request wakes a sandbox that sleeps, as
  // every request about a workspace does.
  entries(
    session: string,
    path: string,
    after?: string,
    signal?: AbortSignal,
  ): Promise<Listed> {
    const query = new URLSearchParams({ limit: String(pageSize.entries) });
    if (path) query.set("path", path);
    if (after) query.set("after", after);
    return this.#get(`${workspaceOf(session)}?${query}`, signal);
  }

  // The entries of the session's workspace whose names have the text,
  // each with its path, and whether there are more.
  found(
    session: string,
    text: string,
    signal?: AbortSignal,
  ): Promise<{ entries: Entry[]; truncated: boolean }> {
    const query = new URLSearchParams({ query: text });
    return this.#get(`${workspaceOf(session)}/search?${query}`, signal);
  }

  // The bytes of the file at the path of the session's workspace, or with
  // first as many of them from its beginning, and the version of the file.
  file(
    session: string,
    path: string,
    first?: number,
    signal?: AbortSignal,
  ): Promise<Read & { version?: string }> {
    const query = new URLSearchParams({ path });
    return this.#patiently(() =>
      this.#bytes(`${workspaceOf(session)}/content?${query}`, first, signal),
    );
  }

  // Writes the bytes to the file at the path of the session's workspace,
  // with the directories above it that are missing, and returns its entry.
  // The API refuses a write whose file is not as unless requires.
  async write(
    session: string,
    path: string,
    bytes: Blob,
    unless: Unless = {},
    signal?: AbortSignal,
  ): Promise<Entry> {
    const query = new URLSearchParams({ path });
    const response = await this.#ask(
      `${workspaceOf(session)}/content?${query}`,
      {
        method: "PUT",
        headers: {
          accept: "application/json",
          "content-type": "application/octet-stream",
          ...(unless.version && { "if-match": `"${unless.version}"` }),
          ...(unless.absent && { "if-none-match": "*" }),
        },
        body: bytes,
        signal,
      },
    );
    return (await response.json()) as Entry;
  }

  // Makes the directory at the path of the session's workspace, with those
  // above it that are missing.
  makeDirectory(session: string, path: string): Promise<Entry> {
    const query = new URLSearchParams({ path });
    return this.#send("PUT", `${workspaceOf(session)}/directory?${query}`);
  }

  // Moves the file or the directory of the session's workspace to another
  // path of it, where nothing is.
  move(session: string, from: string, to: string): Promise<Entry> {
    return this.#send("POST", `${workspaceOf(session)}/move`, {
      body: { from, to },
    });
  }

  // Deletes the file at the path of the session's workspace, or the
  // directory with all that it holds.
  remove(session: string, path: string): Promise<void> {
    const query = new URLSearchParams({ path });
    return this.#send("DELETE", `${workspaceOf(session)}?${query}`);
  }

  // The directory at the path of the session's workspace, or the workspace
  // itself, as a ZIP file.
  async archive(
    session: string,
    path: string,
    signal?: AbortSignal,
  ): Promise<Blob> {
    const query = new URLSearchParams(path ? { path } : {});
    const response = await this.#ask(
      `${workspaceOf(session)}/archive?${query}`,
      {
        signal,
      },
    );
    return response.blob();
  }

  // Opens the stream of what changes in the space, and resolves once it
  // is open, with the changes as the server tells them until the stream
  // ends. The stream tells only what changes after it opens.
  async spaceEvents(
    space: string,
    signal: AbortSignal,
  ): Promise<AsyncGenerator<SpaceEvent>> {
    const response = await this.#ask(
      `/v1/spaces/${encodeURIComponent(space)}/events`,
      { headers: { accept: "text/event-stream" }, signal },
    );
    return (async function* () {
      for await (const { event: type, data } of events(response)) {
        const told = JSON.parse(data) as object;
        if (type === "session") yield { type, session: told as Session };
        else if (type === "deleted") {
          yield { type, ...told } as SpaceEvent;
        } else if (
          type === "space" ||
          type === "agent" ||
          type === "model_provider" ||
          type === "mcp_server" ||
          type === "sandbox"
        ) {
          yield { type };
        }
      }
    })();
  }

  // Opens the stream of the session's events, and resolves once it is
  // open, with the events as the server tells them until the stream ends.
  // after is the ID of the last event that a stream before told, from
  // which this one goes on: without it, the stream tells what happens
  // from now.
  async sessionEvents(
    session: string,
    after: string | undefined,
    signal: AbortSignal,
  ): Promise<AsyncGenerator<SessionEvent>> {
    const response = await this.#ask(
      `/v1/sessions/${encodeURIComponent(session)}/events`,
      {
        headers: {
          accept: "text/event-stream",
          ...(after && { "last-event-id": after }),
        },
        signal,
      },
    );
    return (async function* (): AsyncGenerator<SessionEvent> {
      for await (const { event: type, id, data } of events(response)) {
        const told = JSON.parse(data) as object;
        if (type === "session") yield { type, session: told as Session };
        else if (type === "context") {
          yield { type, id, context: told as Context };
        } else if (type === "title") {
          yield { type, id, title: (told as { title: string }).title };
        } else if (type === "resources") {
          yield { type, id, resources: told as Resources };
        } else if (type === "background") {
          yield { type, id, background: told as SessionWork };
        } else if (type === "work") {
          yield { type, id, work: told as Work };
        } else if (type === "approval") {
          yield { type, id, approval: told as WorkApproval };
        } else if (type === "output") {
          yield { type, id };
        } else if (type === "sandbox") {
          yield {
            type,
            id,
            ...(told as Pick<
              SessionEvent & { type: "sandbox" },
              "task" | "state"
            >),
          };
        } else if (type === undefined || type === "task") {
          yield {
            type: "task",
            id,
            ...(told as Pick<
              SessionEvent & { type: "task" },
              "task" | "seq" | "replaces" | "sender"
            >),
          };
        }
      }
    })();
  }

  // Reads, and again after each of the pauses, in milliseconds, if the API has
  // no room, as when many windows read at once. Nobody else tries a read again
  // for that.
  async #patiently<T>(
    read: () => Promise<T>,
    pauses = [1000, 2000, 4000],
  ): Promise<T> {
    for (const pause of pauses) {
      try {
        return await read();
      } catch (error) {
        if (!(error instanceof ApiError && error.status === 429)) throw error;
      }
      await new Promise((resolve) => setTimeout(resolve, pause));
    }
    return read();
  }

  // Reads a file of a conversation when few enough others are read. Those that
  // other windows read are over soon.
  #file<T>(read: () => Promise<T>): Promise<T> {
    return this.#few(() => this.#patiently(read, [200, 400, 800, 1600]));
  }

  // Sends the request, and resolves with the answer if the API took it.
  async #ask(path: string, init: RequestInit): Promise<Response> {
    // Called on its own: a browser's fetch refuses to be another object's
    // method.
    const send = this.#fetch;
    const response = await send(this.#base + path, init);
    if (!response.ok) throw await refusal(response);
    return response;
  }

  // The bytes at the path, or with first as many of them from the
  // beginning, how large all of them are unless the answer did not show
  // it, and the version that the answer names.
  async #bytes(
    path: string,
    first?: number,
    signal?: AbortSignal,
  ): Promise<Read & { version?: string }> {
    const send = this.#fetch;
    const response = await send(this.#base + path, {
      ...(first !== undefined && {
        headers: { range: `bytes=${first < 0 ? first : `0-${first - 1}`}` },
      }),
      signal,
    });
    // What has nothing in it has no first bytes.
    if (response.status === 416) return { bytes: new Blob([]), size: 0 };
    if (!response.ok) throw await refusal(response);
    const bytes = await response.blob();
    const version = response.headers.get("etag")?.replace(/^"|"$/g, "");
    if (response.status !== 206) return { bytes, size: bytes.size, version };
    const whole = /\/(\d+)$/.exec(response.headers.get("content-range") ?? "");
    return { bytes, size: whole ? Number(whole[1]) : undefined, version };
  }

  async #get<T>(path: string, signal?: AbortSignal): Promise<T> {
    return (await this.#read<T>(path, signal)).value;
  }

  // Reads what is at the path, with the version that the answer names.
  #read<T>(path: string, signal?: AbortSignal): Promise<Versioned<T>> {
    return this.#patiently(async () => {
      const response = await this.#ask(path, {
        headers: { accept: "application/json" },
        signal,
      });
      return {
        value: (await response.json()) as T,
        version: response.headers.get("etag") ?? undefined,
      };
    });
  }

  // Sends a request that changes something, and resolves with the answer,
  // or with nothing if the answer has no content. version is the version
  // of what the request replaces, if it replaces only that, and unless tells
  // that it makes something only if there is none yet.
  async #send<T>(
    method: string,
    path: string,
    {
      body,
      signal,
      version,
      unless,
    }: {
      body?: object;
      signal?: AbortSignal;
      version?: string;
      unless?: boolean;
    } = {},
  ): Promise<T> {
    const response = await this.#ask(path, {
      method,
      headers: {
        accept: "application/json",
        ...(body && { "content-type": "application/json" }),
        ...(version && { "if-match": version }),
        ...(unless && { "if-none-match": "*" }),
      },
      ...(body && { body: JSON.stringify(body) }),
      signal,
    });
    return (response.status === 204 ? undefined : await response.json()) as T;
  }
}

// The path of the requests about the session's workspace.
function workspaceOf(session: string): string {
  return `/v1/sessions/${encodeURIComponent(session)}/workspace`;
}

// The path of a turn of the session, and of an open request of its work, where
// their long values are.
export function turnPath(session: string, turn: string): string {
  return `/v1/sessions/${encodeURIComponent(session)}/turns/${encodeURIComponent(turn)}`;
}
export function approvalPath(session: string, approval: string): string {
  return `/v1/sessions/${encodeURIComponent(session)}/approvals/${encodeURIComponent(approval)}`;
}

// The path of the requests about the session's sandbox.
const sandboxPath = (session: string): string =>
  `/v1/sessions/${encodeURIComponent(session)}/sandbox`;

// The path of the requests about a work of the session.
export function workOf(session: string, work: string): string {
  return `/v1/sessions/${encodeURIComponent(session)}/work/${encodeURIComponent(work)}`;
}

// What stands in front of the API may refuse a request too, and not as the
// API does.
async function refusal(response: Response): Promise<ApiError> {
  const text = await response.text();
  try {
    const body: unknown = JSON.parse(text);
    if (
      typeof body === "object" &&
      body !== null &&
      "code" in body &&
      typeof body.code === "string" &&
      "message" in body &&
      typeof body.message === "string"
    ) {
      return new ApiError(response.status, body.code, body.message);
    }
  } catch {
    // Not JSON.
  }
  const said = text.trim().split("\n", 1)[0] || response.statusText;
  return new ApiError(response.status, "", said || `HTTP ${response.status}`);
}

// The events of a response that streams them, as the server sends each.
export async function* events(response: Response) {
  const reader = response
    .body!.pipeThrough(new TextDecoderStream())
    .pipeThrough(new EventSourceParserStream())
    .getReader();
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) return;
      yield value;
    }
  } finally {
    await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}
