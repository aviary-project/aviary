import type { AuditEntry, Role, Sandbox } from "../../client/api.ts";
import { roleName } from "../../shell/roles.ts";
import { dayAndTime } from "../../ui/when.ts";
import { sizeOf } from "../agents/sandboxes.ts";

// What each kind of thing is called where the audit log tells of one.
const kinds: Record<string, string> = {
  spaces: "space",
  members: "member",
  keys: "key",
  tokens: "token",
  secret_stores: "secret store",
  model_providers: "provider",
  mcp_servers: "MCP server",
  sandboxes: "sandbox",
  agents: "agent",
};

// The kinds that a person narrows the log to, by what they are called together.
export type Choices = readonly { value: string; name: string }[];

const all = { value: "", name: "All changes" };
const agents = { value: "agents", name: "Agents" };
const sandboxes = { value: "sandboxes", name: "Sandboxes" };
const connections = {
  value: "model_providers mcp_servers secret_stores",
  name: "Connections",
};

export const narrowed: Choices = [
  all,
  { value: "members", name: "Members" },
  { value: "keys", name: "Keys" },
  agents,
  sandboxes,
  connections,
  { value: "sessions", name: "Sessions" },
];

// Those of what the editors of a space build.
export const built: Choices = [all, agents, sandboxes, connections];

// What an entry says after who did it: a verb, what it was done to, and what of it.
export interface Says {
  verb: string;
  what: string;
  tail?: string;
  note?: string;
}

const a = (role: string) => (role === "User" ? `a ${role}` : `an ${role}`);

const done: Record<string, string> = {
  create: "created",
  update: "changed",
  delete: "deleted",
};

const inSessions: Record<string, string> = {
  stop: "stopped work in a session of",
  end: "ended a session of",
  delete: "deleted a session of",
  answer: "answered in a session of",
};

export function saysOf(entry: AuditEntry): Says {
  const { kind, action, name, before = {}, after = {} } = entry;
  if (kind === "sessions") {
    return {
      verb: inSessions[action] ?? action,
      what: entry.owner?.name ?? "",
      note: entry.agent,
    };
  }
  // A member is named by its kind too, as users/ada.
  const what = kind === "members" ? name.replace(/^\w+\//, "") : name;
  if (kind === "members") {
    const role = after.role as Role | undefined;
    if (action === "create")
      return { verb: "added", what, tail: role && `as ${a(roleName(role))}` };
    if (action === "delete") return { verb: "removed", what };
    if (role)
      return {
        verb: "made",
        what,
        tail: a(roleName(role)),
        note: `Was ${a(roleName(before.role as Role))}`,
      };
  }
  const verb =
    kind === "keys" || kind === "tokens"
      ? action === "create"
        ? "made"
        : action === "delete"
          ? "revoked"
          : "begins" in after
            ? "rotated"
            : "changed"
      : done[action];
  return {
    verb: `${verb} the ${kinds[kind] ?? kind}`,
    what,
    tail:
      entry.owner && entry.owner.id !== entry.by?.id
        ? `of ${entry.owner.name}`
        : undefined,
    note:
      action === "update" ? fieldsOf(entry).map(labelOf).join(", ") : undefined,
  };
}

// The fields that differ, in the order in which they are told.
export const fieldsOf = ({ before = {}, after = {} }: AuditEntry): string[] => [
  ...new Set([...Object.keys(before), ...Object.keys(after)]),
];

const labels: Record<string, string> = {
  api_key: "API key",
  url: "URL",
  mcp_servers: "MCP servers",
  a2ui: "A2UI",
  display_name: "Display name",
  max_active_sessions: "Active sessions",
  begins: "Key",
  replaced: "Old key",
  expires_at: "Expires",
  env: "Environment",
  resources: "Size",
};

// What a field of the API is called.
export function labelOf(field: string): string {
  const words = field.replaceAll("_", " ");
  return labels[field] ?? words.charAt(0).toUpperCase() + words.slice(1);
}

// What a field had, in words. What differs only in a secret looks the same before and after.
export function valueOf(field: string, value: unknown): string {
  if (value === undefined || value === null || value === "") return "None";
  if (field === "role") return roleName(value as Role);
  if (field.endsWith("_at")) return dayAndTime(String(value));
  if (typeof value === "boolean") return value ? "On" : "Off";
  if (typeof value === "string" || typeof value === "number")
    return String(value);
  if (Array.isArray(value))
    return (
      value
        .map((one) =>
          field === "editable" ? labelOf(String(one)) : valueOf(field, one),
        )
        .join(", ") || "None"
    );
  // The values of variables are left out.
  if (field === "env") return Object.keys(value).join(", ");
  if (field === "resources")
    return sizeOf((value as Sandbox["resources"]).limits);
  const of = value as Record<string, string>;
  if (field === "vault") return `${of.address} ${of.mount}/${of.path}`;
  if (of.begins) return `${of.begins} until ${dayAndTime(of.expires_at!)}`;
  // A header, or who a member is.
  if (of.name && Object.keys(of).length > 1) return of.name;
  if (of.secret) return "Stored secret";
  const ref = (of.store_ref ?? of.secret_ref) as unknown as
    { name: string; key: string } | undefined;
  return ref ? `${ref.name}/${ref.key}` : "Set";
}
