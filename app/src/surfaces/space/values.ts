import {
  type Agent,
  displayName,
  type Header,
  type Value,
} from "../../client/api.ts";

// How a value is filled in: not at all, in plain text, as a secret, as the
// secret that is stored already, as a key of a secret store of the space, or,
// for a key alone, as the token of each turn's sender.
export type Kind = "none" | "plain" | "secret" | "stored" | "key" | "sender";

// A value as a form has it: its kind, and the text of that kind, which is
// the value itself or the name of the key, and then the secret store.
export interface Filled {
  kind: Kind;
  text: string;
  store?: string;
}

// A header as a form has it.
export type FilledHeader = Filled & { name: string };

// The value as a form has it. auth is how the endpoint knows its callers,
// if not by a key.
export function filledOf(value?: Value, auth?: string): Filled {
  if (auth === "user_token") return { kind: "sender", text: "" };
  if (!value) return { kind: "none", text: "" };
  if ("value" in value) return { kind: "plain", text: value.value };
  if ("store_ref" in value) {
    const { name, key } = value.store_ref;
    return { kind: "key", text: key, store: name };
  }
  // Only a resource names a key of a Kubernetes Secret: whoever changes it by
  // hand gives the value.
  if ("secret_ref" in value) return { kind: "secret", text: "" };
  return { kind: "stored", text: "" };
}

// The value that a request gives for what the form has, if it gives one.
export function valueOf({ kind, text, store }: Filled): Value | undefined {
  if (kind === "plain") return { value: text };
  if (kind === "secret") return { secret: { value: text } };
  if (kind === "stored") return { secret: { stored: true } };
  if (kind === "key") return { store_ref: { name: store!, key: text.trim() } };
  return undefined;
}

export function headersOf(headers: Header[] = []): FilledHeader[] {
  return headers.map((header) => ({ name: header.name, ...filledOf(header) }));
}

// How the values of headers are kept, by the names of the headers.
export function kindsOf(headers: Header[] = []): Record<string, Kind> {
  return Object.fromEntries(
    headers.map((header) => [header.name, filledOf(header).kind]),
  );
}

// The headers that a request gives for those of the form.
export function headersFrom(filled: FilledHeader[]): Header[] {
  return filled.map(({ name, ...value }) => ({
    name: name.trim().toLowerCase(),
    ...valueOf(value)!,
  }));
}

// What is wrong with a value that the form has, if anything: one of a
// kind that has a text needs the text.
export function wrongWith({ kind, text }: Filled): string | undefined {
  if (kind === "key" && !text.trim()) return "Give a key";
  if ((kind === "plain" || kind === "secret") && !text) return "Give a value";
  return undefined;
}

// The most characters of the name of what a space holds, and of an MCP server,
// whose tools begin with it.
const longest = 63;
export const longestServer = 32;

// What is wrong with the name of something new, if anything: held has what the
// space has of the kind.
export function misnamed(
  name: string,
  held: readonly { name: string }[],
  most = longest,
): string | undefined {
  const given = name.trim();
  if (!given) return "Give a name";
  if (given.length > most || !/^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/.test(given))
    return `Give at most ${most} lowercase letters, digits and dashes, with a letter or digit at both ends`;
  return held.some((other) => other.name === given)
    ? "The space has one of this name already"
    : undefined;
}

// The name that a title suggests, which is empty if the title has no letter that
// a name can have.
export function nameFrom(title: string): string {
  return title
    .normalize("NFKD")
    .replace(/\p{M}/gu, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-/, "")
    .slice(0, longest)
    .replace(/-$/, "");
}

// What is wrong with the name of a header, if anything.
export function wrongName(name: string): string | undefined {
  if (!name.trim()) return "Give a name";
  return /^[a-z0-9._~-]+$/i.test(name.trim())
    ? undefined
    : "A header's name has letters, digits, -, ., _ and ~";
}

// How a value is kept, in a few words, for a list.
export function brief(value?: Value, auth?: string): string {
  if (auth === "user_token") return "Sender's token";
  if (!value) return "No key";
  if ("store_ref" in value) return `Secret store · ${keyIn(value.store_ref)}`;
  if ("secret_ref" in value) return `Secret · ${keyIn(value.secret_ref)}`;
  return "secret" in value ? "Stored secret" : "Plain text";
}

// A key with what has it.
export function keyIn({ name, key }: { name: string; key: string }): string {
  return `${name}/${key}`;
}

// What the turns of the agents that use something do once it is deleted: they
// fail, or go on.
export function without(agents: Agent[], turns: string): string {
  if (agents.length === 0) return "No agent uses it.";
  return agents.length === 1
    ? `The turns of ${displayName(agents[0]!)} ${turns} without it.`
    : `The turns of the ${agents.length} agents that use it ${turns} without it.`;
}
